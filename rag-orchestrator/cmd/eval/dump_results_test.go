package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	augurv2 "alt/gen/proto/alt/augur/v2"
	"rag-orchestrator/eval"
	"rag-orchestrator/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type dumpedCitationWire struct {
	Index     int    `json:"index"`
	ArticleID string `json:"article_id"`
}

type dumpedCaseWire struct {
	CaseID              string               `json:"case_id"`
	Category            string               `json:"category"`
	Query               string               `json:"query"`
	Answer              string               `json:"answer"`
	Citations           []dumpedCitationWire `json:"citations"`
	RetrievedArticleIDs []string             `json:"retrieved_article_ids"`
	IntentClassified    string               `json:"intent_classified"`
	Fallback            bool                 `json:"fallback"`
	Passed              bool                 `json:"passed"`
	FailureReasons      []string             `json:"failure_reasons"`
	WallSeconds         float64              `json:"wall_seconds"`
	TTFTSeconds         *float64             `json:"ttft_seconds"`
	Error               string               `json:"error"`
}

func connectStreamResponses(t *testing.T, msgs []*augurv2.StreamChatResponse) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	for _, msg := range msgs {
		payload, err := proto.Marshal(msg)
		require.NoError(t, err)
		var hdr [5]byte
		hdr[0] = 0x00
		n := len(payload)
		if n < 0 || n > math.MaxUint32 {
			t.Fatalf("connect frame payload too large: %d", n)
			return nil
		}
		binary.BigEndian.PutUint32(hdr[1:], uint32(n))
		_, err = buf.Write(hdr[:])
		require.NoError(t, err)
		_, err = buf.Write(payload)
		require.NoError(t, err)
	}
	// Connect server-streaming end-of-stream envelope: flags=0x02, len=2, body="{}"
	_, err := buf.Write([]byte{0x02, 0x00, 0x00, 0x00, 0x02, '{', '}'})
	require.NoError(t, err)

	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"application/connect+proto"},
		},
		Body: io.NopCloser(bytes.NewReader(buf.Bytes())),
	}
}

func readDumpFileFromDir(t *testing.T, dir, name string) ([]dumpedCaseWire, []map[string]any) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })

	data, err := root.ReadFile(name)
	require.NoError(t, err)

	var typed []dumpedCaseWire
	require.NoError(t, json.Unmarshal(data, &typed))

	var raw []map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))

	return typed, raw
}

func TestParseFlags_DumpResultsFlag(t *testing.T) {
	t.Run("registers -dump-results with empty default and preserves existing report/baseline/diff flags", func(t *testing.T) {
		_, fs, parseErr := parseEvalFlagsForTest(t, nil)
		require.Empty(t, parseErr)

		dumpFlag := fs.Lookup("dump-results")
		require.NotNil(t, dumpFlag, "-dump-results flag must be registered")
		assert.Empty(t, dumpFlag.DefValue, "-dump-results default must be empty")

		require.NotNil(t, fs.Lookup("report"))
		require.NotNil(t, fs.Lookup("baseline"))
		require.NotNil(t, fs.Lookup("diff"))
	})

	t.Run("parses -dump-results alongside -report, -baseline, and -diff", func(t *testing.T) {
		opts, fs, parseErr := parseEvalFlagsForTest(t, []string{
			"-dump-results", "/tmp/eval-dump.json",
			"-report", "/tmp/eval-report.json",
			"-baseline", "/tmp/eval-baseline.json",
			"-diff", "/tmp/eval-diff.json",
		})
		require.Empty(t, parseErr, "parseFlags must accept -dump-results")

		require.NotNil(t, fs.Lookup("dump-results"))
		assert.Equal(t, "/tmp/eval-dump.json", fs.Lookup("dump-results").Value.String())
		assert.Equal(t, "/tmp/eval-report.json", opts.reportPath)
		assert.Equal(t, "/tmp/eval-baseline.json", opts.baselinePath)
		assert.Equal(t, "/tmp/eval-diff.json", opts.diffPath)
	})
}

func TestRun_StreamChatDumpResultsJSONShape(t *testing.T) {
	clearEvalTokenEnvs(t)

	tmpDir := t.TempDir()
	goldenPath := filepath.Join(tmpDir, "golden.json")
	goldenBody := `[
		{
			"id": "case-pass",
			"query": "Why did latency drop after the cache change?",
			"category": "causal",
			"expected": {
				"retrieval_scope": "global",
				"expected_intent": "causal_explanation",
				"min_answer_length": 10,
				"requires_citations": true,
				"expected_citation_article_ids": ["art-10"]
			}
		},
		{
			"id": "case-fallback-no-delta",
			"query": "What changed in the undocumented subsystem?",
			"category": "recall-miss",
			"expected": {
				"retrieval_scope": "global",
				"min_answer_length": 20,
				"requires_citations": true
			}
		},
		{
			"id": "case-stream-error",
			"query": "Summarize this week's benchmarks.",
			"category": "synthesis",
			"expected": {
				"retrieval_scope": "global",
				"requires_citations": true
			}
		}
	]`
	require.NoError(t, os.WriteFile(goldenPath, []byte(goldenBody), fsperm.SecretFile))

	baselinePath := filepath.Join(tmpDir, "baseline.json")
	require.NoError(t, eval.SaveReport(eval.EvalReport{
		Timestamp: "2026-12-01T00:00:00Z",
		Profile:   eval.ProfileSummary{Name: "baseline", EmbedderModel: "bge-m3"},
		CaseCount: 3,
	}, baselinePath))

	reportPath := filepath.Join(tmpDir, "report.json")
	diffPath := filepath.Join(tmpDir, "diff.json")
	dumpPath := filepath.Join(tmpDir, "dump.json")

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "stream-chat",
		"-profiles", writeMinimalProfilesFile(t),
		"-golden", goldenPath,
		"-report", reportPath,
		"-baseline", baselinePath,
		"-diff", diffPath,
		"-dump-results", dumpPath,
	})
	require.Empty(t, parseErr, "parseFlags must accept -dump-results")

	callIdx := 0
	installRoundTripper(t, roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		callIdx++
		switch callIdx {
		case 1:
			return connectStreamResponses(t, []*augurv2.StreamChatResponse{
				{
					Kind: "meta",
					Payload: &augurv2.StreamChatResponse_Meta{
						Meta: &augurv2.MetaPayload{
							Citations: []*augurv2.Citation{
								{RefId: "art-10", Title: "Cache Study"},
								{RefId: "art-20", Title: "Disk IO Notes"},
								{RefId: "art-30", Title: "Memory Profile"},
							},
						},
					},
				},
				{
					Kind: "thinking",
					Payload: &augurv2.StreamChatResponse_ThinkingDelta{
						ThinkingDelta: "internal reasoning must not count as content delta",
					},
				},
				{
					Kind: "delta",
					Payload: &augurv2.StreamChatResponse_Delta{
						Delta: "Latency dropped because ",
					},
				},
				{
					Kind: "delta",
					Payload: &augurv2.StreamChatResponse_Delta{
						Delta: "cache hits bypassed disk reads [1][2].",
					},
				},
				{
					Kind: "done",
					Payload: &augurv2.StreamChatResponse_Done{
						Done: &augurv2.DonePayload{
							Answer: "Latency dropped because cache hits bypassed disk reads [1][2].",
							Intent: "causal_explanation",
							Citations: []*augurv2.Citation{
								{RefId: "art-10", Title: "Cache Study"},
								{RefId: "art-20", Title: "Disk IO Notes"},
							},
						},
					},
				},
			}), nil
		case 2:
			return connectStreamResponses(t, []*augurv2.StreamChatResponse{
				{
					Kind: "meta",
					Payload: &augurv2.StreamChatResponse_Meta{
						Meta: &augurv2.MetaPayload{
							Citations: []*augurv2.Citation{
								{RefId: "art-99", Title: "Unrelated"},
							},
						},
					},
				},
				{
					Kind: "thinking",
					Payload: &augurv2.StreamChatResponse_ThinkingDelta{
						ThinkingDelta: "thinking only, no content delta arrives",
					},
				},
				{
					Kind: "fallback",
					Payload: &augurv2.StreamChatResponse_FallbackCode{
						FallbackCode: "insufficient_context",
					},
				},
			}), nil
		default:
			return connectStreamResponses(t, []*augurv2.StreamChatResponse{
				{
					Kind: "error",
					Payload: &augurv2.StreamChatResponse_ErrorMessage{
						ErrorMessage: "upstream generation timeout",
					},
				},
			}), nil
		}
	}))

	require.NoError(t, run(opts, slog.New(slog.DiscardHandler)))
	assert.Equal(t, 3, callIdx)

	// Existing -report and -diff files must still be written untouched.
	_, err := os.Stat(reportPath)
	require.NoError(t, err, "-report must still be written when -dump-results is set")
	_, err = os.Stat(diffPath)
	require.NoError(t, err, "-diff must still be written when -dump-results is set")

	info, err := os.Stat(dumpPath)
	require.NoError(t, err, "-dump-results must write the per-case JSON dump")
	assert.Equal(t, fsperm.SecretFile, info.Mode().Perm(), "dump carries real corpus answers and must be owner-only")

	got, raw := readDumpFileFromDir(t, tmpDir, "dump.json")
	require.Len(t, got, 3)
	require.Len(t, raw, 3)

	// Case 1: passing case with citations, retrieved articles, and non-null TTFT.
	assert.Equal(t, "case-pass", got[0].CaseID)
	assert.Equal(t, eval.CategoryCausal, got[0].Category)
	assert.Equal(t, "Why did latency drop after the cache change?", got[0].Query)
	assert.Equal(t, "Latency dropped because cache hits bypassed disk reads [1][2].", got[0].Answer)
	assert.Equal(t, []dumpedCitationWire{
		{Index: 1, ArticleID: "art-10"},
		{Index: 2, ArticleID: "art-20"},
	}, got[0].Citations)
	assert.Equal(t, []string{"art-10", "art-20", "art-30"}, got[0].RetrievedArticleIDs)
	assert.Equal(t, "causal_explanation", got[0].IntentClassified)
	assert.False(t, got[0].Fallback)
	assert.True(t, got[0].Passed)
	assert.Empty(t, got[0].FailureReasons)
	assert.GreaterOrEqual(t, got[0].WallSeconds, 0.0)
	require.NotNil(t, got[0].TTFTSeconds, "ttft_seconds must be recorded on first content delta")
	assert.GreaterOrEqual(t, *got[0].TTFTSeconds, 0.0)
	assert.LessOrEqual(t, *got[0].TTFTSeconds, got[0].WallSeconds)
	assert.Empty(t, got[0].Error)

	// Case 2: fallback with thinking only and no content delta -> ttft_seconds must be JSON null.
	assert.Equal(t, "case-fallback-no-delta", got[1].CaseID)
	assert.Equal(t, eval.CategoryRecallMiss, got[1].Category)
	assert.Equal(t, "What changed in the undocumented subsystem?", got[1].Query)
	assert.Empty(t, got[1].Answer)
	assert.Empty(t, got[1].Citations)
	assert.Equal(t, []string{"art-99"}, got[1].RetrievedArticleIDs)
	assert.True(t, got[1].Fallback)
	assert.False(t, got[1].Passed)
	assert.NotEmpty(t, got[1].FailureReasons)
	assert.GreaterOrEqual(t, got[1].WallSeconds, 0.0)
	assert.Nil(t, got[1].TTFTSeconds)
	ttftVal, hasTTFTKey := raw[1]["ttft_seconds"]
	assert.True(t, hasTTFTKey, "ttft_seconds key must be present as JSON null when no content delta arrived")
	assert.Nil(t, ttftVal, "thinking events must not populate ttft_seconds; expected JSON null")
	assert.Empty(t, got[1].Error)

	// Case 3: stream error event -> error text preserved and ttft_seconds is JSON null.
	assert.Equal(t, "case-stream-error", got[2].CaseID)
	assert.Equal(t, eval.CategorySynthesis, got[2].Category)
	assert.Equal(t, "Summarize this week's benchmarks.", got[2].Query)
	assert.True(t, got[2].Fallback)
	assert.False(t, got[2].Passed)
	assert.NotEmpty(t, got[2].FailureReasons)
	assert.GreaterOrEqual(t, got[2].WallSeconds, 0.0)
	assert.Nil(t, got[2].TTFTSeconds)
	ttftErrVal, hasTTFTErrKey := raw[2]["ttft_seconds"]
	assert.True(t, hasTTFTErrKey, "ttft_seconds key must be present as JSON null on errored case")
	assert.Nil(t, ttftErrVal)
	assert.Contains(t, got[2].Error, "upstream generation timeout")
}

func TestRun_StreamChatDumpResultsTransportError(t *testing.T) {
	clearEvalTokenEnvs(t)

	tmpDir := t.TempDir()
	dumpPath := filepath.Join(tmpDir, "dump.json")

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "stream-chat",
		"-profiles", writeMinimalProfilesFile(t),
		"-golden", writeMinimalGoldenFile(t),
		"-dump-results", dumpPath,
	})
	require.Empty(t, parseErr, "parseFlags must accept -dump-results")

	installRoundTripper(t, roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	}))

	require.NoError(t, run(opts, slog.New(slog.DiscardHandler)))

	got, raw := readDumpFileFromDir(t, tmpDir, "dump.json")
	require.Len(t, got, 1)
	assert.Equal(t, "c1", got[0].CaseID)
	assert.True(t, got[0].Fallback)
	assert.GreaterOrEqual(t, got[0].WallSeconds, 0.0)
	assert.Nil(t, got[0].TTFTSeconds)
	ttftVal, hasKey := raw[0]["ttft_seconds"]
	assert.True(t, hasKey)
	assert.Nil(t, ttftVal)
	assert.Contains(t, got[0].Error, "connection refused")
}

func TestRun_StreamChatDumpResultsTTFTNullWhenNoContentDelta(t *testing.T) {
	clearEvalTokenEnvs(t)

	tmpDir := t.TempDir()
	dumpPath := filepath.Join(tmpDir, "dump.json")

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "stream-chat",
		"-profiles", writeMinimalProfilesFile(t),
		"-golden", writeMinimalGoldenFile(t),
		"-dump-results", dumpPath,
	})
	require.Empty(t, parseErr, "parseFlags must accept -dump-results")

	// Stream delivers empty delta + done without any non-empty content delta.
	installRoundTripper(t, roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return connectStreamResponses(t, []*augurv2.StreamChatResponse{
			{
				Kind: "delta",
				Payload: &augurv2.StreamChatResponse_Delta{
					Delta: "",
				},
			},
			{
				Kind: "done",
				Payload: &augurv2.StreamChatResponse_Done{
					Done: &augurv2.DonePayload{
						Answer: "Answer delivered only in done payload.",
						Intent: "general",
					},
				},
			},
		}), nil
	}))

	require.NoError(t, run(opts, slog.New(slog.DiscardHandler)))

	got, raw := readDumpFileFromDir(t, tmpDir, "dump.json")
	require.Len(t, got, 1)
	assert.Equal(t, "Answer delivered only in done payload.", got[0].Answer)
	assert.Nil(t, got[0].TTFTSeconds, "empty delta frames must not record TTFT")
	ttftVal, hasKey := raw[0]["ttft_seconds"]
	assert.True(t, hasKey, "ttft_seconds must be present as JSON null")
	assert.Nil(t, ttftVal)
}

func TestRun_StreamChatNoDumpWhenFlagEmpty(t *testing.T) {
	clearEvalTokenEnvs(t)

	outDir := t.TempDir()
	reportPath := filepath.Join(outDir, "report.json")

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "stream-chat",
		"-profiles", writeMinimalProfilesFile(t),
		"-golden", writeMinimalGoldenFile(t),
		"-report", reportPath,
	})
	require.Empty(t, parseErr)

	installRoundTripper(t, roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return connectEndStreamResponse(), nil
	}))

	require.NoError(t, run(opts, slog.New(slog.DiscardHandler)))

	entries, err := os.ReadDir(outDir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the explicitly requested -report file must be written when -dump-results is empty")
	assert.Equal(t, "report.json", entries[0].Name())
}
