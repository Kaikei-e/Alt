package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"rag-orchestrator/eval"
	"rag-orchestrator/internal/usecase"
)

const (
	articleProbeStreamPath = "/v1/rag/answer/stream"
	// Large articles can yield tens of chunks inside a single SSE meta event;
	// cap total stream reads so malformed responses cannot exhaust memory.
	maxMetaStreamBytes = 16 << 20
)

type articleProbeRequest struct {
	Query  string `json:"query"`
	UserID string `json:"user_id"`
}

func effectiveUserID(raw string) string {
	if u := strings.TrimSpace(raw); u != "" {
		return u
	}
	return evalUserID
}

// resolveToken loads a secret with precedence: flag path > file env > value env > empty.
func resolveToken(flagPath, fileEnv, valueEnv string) (string, error) {
	if path := strings.TrimSpace(flagPath); path != "" {
		return readTokenFile(path)
	}
	if fileEnv != "" {
		if path := strings.TrimSpace(os.Getenv(fileEnv)); path != "" {
			return readTokenFile(path)
		}
	}
	if valueEnv != "" {
		if val := strings.TrimSpace(os.Getenv(valueEnv)); val != "" {
			return val, nil
		}
	}
	return "", nil
}

func readTokenFile(path string) (string, error) {
	clean := filepath.Clean(path)
	root, err := os.OpenRoot(filepath.Dir(clean))
	if err != nil {
		return "", fmt.Errorf("read token file %s: %w", path, err)
	}
	defer func() {
		_ = root.Close()
	}()
	data, err := root.ReadFile(filepath.Base(clean))
	if err != nil {
		return "", fmt.Errorf("read token file %s: %w", path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func runArticleProbe(opts options, logger *slog.Logger) error {
	backendToken, err := resolveToken(opts.backendTokenFile, envEvalBackendFile, envEvalBackend)
	if err != nil {
		return err
	}
	ragAPIToken, err := resolveToken(opts.ragAPITokenFile, envRAGAPIFile, envRAGAPI)
	if err != nil {
		return err
	}

	baseAddr, err := resolveArticleProbeAddr(opts)
	if err != nil {
		return err
	}

	goldenPath := eval.ResolveGoldenCasesPath(opts.goldenPath)
	cases, err := eval.LoadGoldenCases(goldenPath)
	if err != nil {
		return err
	}

	probeCases := make([]eval.GoldenCase, 0, len(cases))
	for _, gc := range cases {
		if gc.IsArticleProbe() {
			probeCases = append(probeCases, gc)
		}
	}
	if len(probeCases) == 0 {
		return fmt.Errorf("no article-probe cases found in %s", goldenPath)
	}

	userID := effectiveUserID(opts.userID)
	endpoint := baseAddr + articleProbeStreamPath

	logger.Info("article_probe_started",
		"addr", baseAddr,
		"golden_path", goldenPath,
		"cases", len(probeCases),
		"user_id", userID)

	client := &http.Client{}
	results := make([]eval.ArticleProbeResult, 0, len(probeCases))
	for _, gc := range probeCases {
		res := probeArticleCase(client, endpoint, gc, userID, ragAPIToken, backendToken)
		results = append(results, res)

		logger.Info("article_probe_case_completed",
			"case_id", res.CaseID,
			"article_id", res.ArticleID,
			"hit", res.Hit,
			"position", res.Position,
			"contexts", res.ContextCount,
			"error", res.Error)
	}

	report := eval.SummarizeArticleProbe(results)
	report.Addr = baseAddr
	fmt.Print(eval.FormatArticleProbeReport(report))

	if opts.reportPath != "" {
		if err := eval.SaveArticleProbeReport(report, opts.reportPath); err != nil {
			return err
		}
		logger.Info("report_saved", "path", opts.reportPath)
	}

	return nil
}

func resolveArticleProbeAddr(opts options) (string, error) {
	if addr := strings.TrimSpace(opts.addr); addr != "" {
		return strings.TrimRight(addr, "/"), nil
	}

	profilesPath := opts.profilesPath
	if profilesPath == "" {
		profilesPath = defaultProfilesPath
	}
	profileName := opts.profileName
	if profileName == "" {
		profileName = "baseline"
	}
	profiles, err := eval.LoadProfiles(profilesPath)
	if err != nil {
		return "", err
	}
	profile, err := profiles.Select(profileName)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(strings.TrimSpace(profile.AugurAddr), "/"), nil
}

func probeArticleCase(client *http.Client, endpoint string, gc eval.GoldenCase, userID, ragAPIToken, backendToken string) eval.ArticleProbeResult {
	res := eval.ArticleProbeResult{
		CaseID:            gc.ID,
		ArticleID:         gc.EffectiveArticleID(),
		ExpectedSubstring: gc.ExpectedSubstring,
	}

	ctx, cancel := context.WithTimeout(context.Background(), caseTimeout)
	defer cancel()

	var title string
	if gc.ArticleScope != nil {
		title = gc.ArticleScope.Title
	}
	reqBody, err := json.Marshal(articleProbeRequest{
		Query:  eval.FormatArticleScopedQuery(res.ArticleID, title, gc.Query),
		UserID: userID,
	})
	if err != nil {
		res.Error = fmt.Sprintf("marshal request: %v", err)
		return res
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		res.Error = redactSecrets(fmt.Sprintf("build request: %v", err), ragAPIToken, backendToken)
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("X-Alt-User-Id", userID)
	if ragAPIToken != "" {
		req.Header.Set("Authorization", "Bearer "+ragAPIToken)
	}
	if backendToken != "" {
		req.Header.Set("X-Alt-Backend-Token", backendToken)
	}

	resp, err := client.Do(req)
	if err != nil {
		res.Error = redactSecrets(fmt.Sprintf("request failed: %v", err), ragAPIToken, backendToken)
		return res
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		res.Error = fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		return res
	}

	meta, err := readMetaFromSSE(resp.Body)
	// Cancel immediately after event: meta so the server aborts LLM generation
	// rather than spending GPU time on tokens this retrieval probe ignores.
	cancel()
	_ = resp.Body.Close()
	if err != nil {
		res.Error = redactSecrets(err.Error(), ragAPIToken, backendToken)
		return res
	}

	contexts := make([]string, len(meta.Contexts))
	for i, item := range meta.Contexts {
		contexts[i] = item.ChunkText
	}
	return eval.EvaluateArticleProbeContexts(gc, contexts)
}

func readMetaFromSSE(r io.Reader) (usecase.StreamMeta, error) {
	// bufio.Reader handles arbitrarily long SSE data lines (unlike bufio.Scanner's
	// 64 KiB token limit), which matters when meta carries dozens of article chunks.
	reader := bufio.NewReaderSize(io.LimitReader(r, maxMetaStreamBytes), 64*1024)
	var (
		eventType string
		dataLines []string
	)

	dispatch := func() (usecase.StreamMeta, bool, error) {
		if eventType == "" && len(dataLines) == 0 {
			return usecase.StreamMeta{}, false, nil
		}
		ev := eventType
		data := strings.Join(dataLines, "\n")
		eventType = ""
		dataLines = nil

		switch ev {
		case string(usecase.StreamEventKindMeta):
			var meta usecase.StreamMeta
			if err := json.Unmarshal([]byte(data), &meta); err != nil {
				return usecase.StreamMeta{}, true, fmt.Errorf("decode meta payload: %w", err)
			}
			return meta, true, nil
		case string(usecase.StreamEventKindFallback):
			return usecase.StreamMeta{}, true, fmt.Errorf("stream fallback: %s", strings.TrimSpace(data))
		case string(usecase.StreamEventKindError):
			return usecase.StreamMeta{}, true, fmt.Errorf("stream error: %s", strings.TrimSpace(data))
		case string(usecase.StreamEventKindDone):
			return usecase.StreamMeta{}, true, errors.New("stream completed before meta event")
		default:
			return usecase.StreamMeta{}, false, nil
		}
	}

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				if meta, done, dispatchErr := dispatch(); done {
					return meta, dispatchErr
				}
			} else if !strings.HasPrefix(trimmed, ":") {
				field, value, found := strings.Cut(trimmed, ":")
				if found && strings.HasPrefix(value, " ") {
					value = value[1:]
				}
				switch field {
				case "event":
					eventType = value
				case "data":
					dataLines = append(dataLines, value)
				}
			}
		}

		if err != nil {
			if errors.Is(err, io.EOF) {
				if meta, done, dispatchErr := dispatch(); done {
					return meta, dispatchErr
				}
				return usecase.StreamMeta{}, errors.New("stream ended before meta event")
			}
			return usecase.StreamMeta{}, fmt.Errorf("read sse stream: %w", err)
		}
	}
}

func redactSecrets(msg string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[REDACTED]")
		}
	}
	return msg
}
