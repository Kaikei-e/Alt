package main

import (
	"bytes"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rag-orchestrator/eval"
	"rag-orchestrator/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testBackendTokenEnv     = "EVAL_BACKEND_TOKEN"
	testBackendTokenFileEnv = "EVAL_BACKEND_TOKEN_FILE"
	testRAGAPITokenEnv      = "RAG_API_TOKEN"
	testRAGAPITokenFileEnv  = "RAG_API_TOKEN_FILE"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func installRoundTripper(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	orig := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() {
		http.DefaultTransport = orig
	})
}

func parseEvalFlagsForTest(t *testing.T, args []string) (options, *flag.FlagSet, string) {
	t.Helper()
	origFS := flag.CommandLine
	origArgs := os.Args

	var errBuf bytes.Buffer
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(&errBuf)
	flag.CommandLine = fs
	os.Args = append([]string{"eval"}, args...)

	t.Cleanup(func() {
		flag.CommandLine = origFS
		os.Args = origArgs
	})

	opts := parseFlags()
	return opts, fs, errBuf.String()
}

func connectEndStreamResponse() *http.Response {
	// Connect server-streaming end-of-stream envelope: flags=0x02, len=2, body="{}"
	frame := []byte{0x02, 0x00, 0x00, 0x00, 0x02, '{', '}'}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"application/connect+proto"},
		},
		Body: io.NopCloser(bytes.NewReader(frame)),
	}
}

func writeMinimalGoldenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "golden.json")
	body := `[{"id":"c1","query":"Example query","category":"recall-miss","expected":{"retrieval_scope":"global"}}]`
	require.NoError(t, os.WriteFile(p, []byte(body), fsperm.SecretFile))
	return p
}

func writeMinimalProfilesFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "profiles.json")
	body := `[{
		"name":"baseline",
		"augur_addr":"http://augur.local:9011",
		"embedder":{"endpoint":"http://embed.local:11435","model":"bge-m3","dimensions":1024},
		"rerank":{"enabled":true,"model":"cl-nagoya/ruri-v3-reranker-310m","top_k":10},
		"retrieval":{"vector_limit":50,"bm25_limit":50,"hybrid_alpha":0.3,"rrf_k":60}
	}]`
	require.NoError(t, os.WriteFile(p, []byte(body), fsperm.SecretFile))
	return p
}

func clearEvalTokenEnvs(t *testing.T) {
	t.Helper()
	t.Setenv(eval.GoldenCasesPathEnv, "")
	t.Setenv(testBackendTokenEnv, "")
	t.Setenv(testBackendTokenFileEnv, "")
	t.Setenv(testRAGAPITokenEnv, "")
	t.Setenv(testRAGAPITokenFileEnv, "")
}

func TestParseFlags_EvalHarnessFlags(t *testing.T) {
	t.Run("registers -user-id, -mode, -backend-token-file, and -rag-api-token-file with safe defaults", func(t *testing.T) {
		_, fs, parseErr := parseEvalFlagsForTest(t, nil)
		require.Empty(t, parseErr)

		userFlag := fs.Lookup("user-id")
		require.NotNil(t, userFlag, "-user-id flag must be registered")
		assert.Equal(t, evalUserID, userFlag.DefValue, "-user-id default must remain the synthetic eval user")

		modeFlag := fs.Lookup("mode")
		require.NotNil(t, modeFlag, "-mode flag must be registered")
		assert.Equal(t, "stream-chat", modeFlag.DefValue, "-mode default must be stream-chat")

		backendTokFlag := fs.Lookup("backend-token-file")
		require.NotNil(t, backendTokFlag, "-backend-token-file flag must be registered")
		assert.Empty(t, backendTokFlag.DefValue)

		ragTokFlag := fs.Lookup("rag-api-token-file")
		require.NotNil(t, ragTokFlag, "-rag-api-token-file flag must be registered")
		assert.Empty(t, ragTokFlag.DefValue)
	})

	t.Run("accepts article-probe mode, custom user-id, and token file flags", func(t *testing.T) {
		_, fs, parseErr := parseEvalFlagsForTest(t, []string{
			"-mode", "article-probe",
			"-user-id", "11111111-2222-4333-8444-555555555555",
			"-backend-token-file", "/tmp/backend.jwt",
			"-rag-api-token-file", "/tmp/rag-api.tok",
			"-addr", "http://127.0.0.1:9010",
		})
		require.Empty(t, parseErr)

		require.NotNil(t, fs.Lookup("mode"))
		assert.Equal(t, "article-probe", fs.Lookup("mode").Value.String())
		require.NotNil(t, fs.Lookup("user-id"))
		assert.Equal(t, "11111111-2222-4333-8444-555555555555", fs.Lookup("user-id").Value.String())
		require.NotNil(t, fs.Lookup("backend-token-file"))
		assert.Equal(t, "/tmp/backend.jwt", fs.Lookup("backend-token-file").Value.String())
		require.NotNil(t, fs.Lookup("rag-api-token-file"))
		assert.Equal(t, "/tmp/rag-api.tok", fs.Lookup("rag-api-token-file").Value.String())
	})
}

func TestRun_StreamChatBackendTokenAndRedaction(t *testing.T) {
	t.Run("sends X-Alt-Backend-Token from EVAL_BACKEND_TOKEN and never logs it", func(t *testing.T) {
		const secretJWT = "eyJhbGciOiJIUzI1NiJ9.super-secret-eval-jwt.sig"
		clearEvalTokenEnvs(t)
		t.Setenv(testBackendTokenEnv, secretJWT)

		var capturedToken string
		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			capturedToken = req.Header.Get("X-Alt-Backend-Token")
			return connectEndStreamResponse(), nil
		}))

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

		opts := options{
			profileName:  "baseline",
			profilesPath: writeMinimalProfilesFile(t),
			goldenPath:   writeMinimalGoldenFile(t),
		}
		require.NoError(t, run(opts, logger))

		assert.Equal(t, secretJWT, capturedToken, "StreamChat must send X-Alt-Backend-Token when EVAL_BACKEND_TOKEN is set")
		assert.NotContains(t, logBuf.String(), secretJWT, "backend token must never appear in logs")
	})

	t.Run("backend token file flag trims whitespace, overrides env var, and never logs token", func(t *testing.T) {
		const fileJWT = "eyJhbGciOiJIUzI1NiJ9.token-from-file-flag.sig"
		const envJWT = "eyJhbGciOiJIUzI1NiJ9.token-from-env-fallback.sig"
		clearEvalTokenEnvs(t)
		t.Setenv(testBackendTokenEnv, envJWT)

		tokPath := filepath.Join(t.TempDir(), "backend.jwt")
		require.NoError(t, os.WriteFile(tokPath, []byte(fileJWT+"\n"), fsperm.SecretFile))

		opts, _, parseErr := parseEvalFlagsForTest(t, []string{
			"-profiles", writeMinimalProfilesFile(t),
			"-golden", writeMinimalGoldenFile(t),
			"-backend-token-file", tokPath,
		})
		require.Empty(t, parseErr, "parseFlags must accept -backend-token-file")

		var capturedToken string
		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			capturedToken = req.Header.Get("X-Alt-Backend-Token")
			return connectEndStreamResponse(), nil
		}))

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		require.NoError(t, run(opts, logger))

		assert.Equal(t, fileJWT, capturedToken)
		logs := logBuf.String()
		assert.NotContains(t, logs, fileJWT, "file-loaded backend token must never appear in logs")
		assert.NotContains(t, logs, envJWT, "env backend token must never appear in logs")
	})

	t.Run("omits X-Alt-Backend-Token when neither env nor file flag is set", func(t *testing.T) {
		clearEvalTokenEnvs(t)

		var hasBackendHeader bool
		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, hasBackendHeader = req.Header["X-Alt-Backend-Token"]
			return connectEndStreamResponse(), nil
		}))

		opts := options{
			profileName:  "baseline",
			profilesPath: writeMinimalProfilesFile(t),
			goldenPath:   writeMinimalGoldenFile(t),
		}
		require.NoError(t, run(opts, slog.New(slog.DiscardHandler)))
		assert.False(t, hasBackendHeader, "X-Alt-Backend-Token must be optional and omitted when unset")
	})

	t.Run("unreadable backend token file returns error without leaking env secret", func(t *testing.T) {
		const envSecret = "do-not-leak-this-secret"
		clearEvalTokenEnvs(t)
		t.Setenv(testBackendTokenEnv, envSecret)

		opts, _, parseErr := parseEvalFlagsForTest(t, []string{
			"-profiles", writeMinimalProfilesFile(t),
			"-golden", writeMinimalGoldenFile(t),
			"-backend-token-file", filepath.Join(t.TempDir(), "missing.jwt"),
		})
		require.Empty(t, parseErr, "parseFlags must accept -backend-token-file")

		err := run(opts, slog.New(slog.DiscardHandler))
		require.Error(t, err)
		assert.NotContains(t, err.Error(), envSecret)
	})
}

func TestRun_StreamChatUserIDFlagAndPersistenceWarning(t *testing.T) {
	t.Run("non-default -user-id sets X-Alt-User-Id and logs a loud WARN about conversation persistence", func(t *testing.T) {
		const realUserID = "11111111-2222-4333-8444-555555555555"
		clearEvalTokenEnvs(t)

		opts, _, parseErr := parseEvalFlagsForTest(t, []string{
			"-profiles", writeMinimalProfilesFile(t),
			"-golden", writeMinimalGoldenFile(t),
			"-user-id", realUserID,
		})
		require.Empty(t, parseErr, "parseFlags must accept -user-id")

		var capturedUserID string
		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			capturedUserID = req.Header.Get("X-Alt-User-Id")
			return connectEndStreamResponse(), nil
		}))

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		require.NoError(t, run(opts, logger))

		assert.Equal(t, realUserID, capturedUserID)
		logs := logBuf.String()
		assert.Contains(t, logs, "level=WARN", "StreamChat with non-default -user-id must emit a WARN log")
		assert.Contains(t, strings.ToLower(logs), "persist",
			"warning must state that StreamChat persists conversations under that user")
		assert.Contains(t, logs, realUserID)
	})

	t.Run("default synthetic eval user-id emits no persistence warning", func(t *testing.T) {
		clearEvalTokenEnvs(t)

		opts, _, parseErr := parseEvalFlagsForTest(t, []string{
			"-profiles", writeMinimalProfilesFile(t),
			"-golden", writeMinimalGoldenFile(t),
		})
		require.Empty(t, parseErr)

		var capturedUserID string
		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			capturedUserID = req.Header.Get("X-Alt-User-Id")
			return connectEndStreamResponse(), nil
		}))

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		require.NoError(t, run(opts, logger))

		assert.Equal(t, evalUserID, capturedUserID)
		assert.NotContains(t, logBuf.String(), "level=WARN",
			"default synthetic eval user-id must not emit a persistence warning")
	})
}
