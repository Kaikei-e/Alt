// Augur eval benchmark runner — replays golden cases through the live pipeline
// via Connect-RPC and reports retrieval, rerank and generation scores separately.
//
// Two profiles run over the same golden set produce two reports that -baseline
// turns into an A/B delta table.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	augurv2 "alt/gen/proto/alt/augur/v2"
	"alt/gen/proto/alt/augur/v2/augurv2connect"
	"rag-orchestrator/eval"
	"rag-orchestrator/internal/fsperm"
)

// evalUserID is the synthetic caller identity for eval runs against
// StreamChat, which requires an authenticated X-Alt-User-Id header.
const evalUserID = "00000000-0000-0000-0000-000000000001"

// ragDBDSNEnv holds the read-only connection string the golden case generator uses.
const ragDBDSNEnv = "EVAL_RAG_DB_DSN"

const (
	modeStreamChat   = "stream-chat"
	modeArticleProbe = "article-probe"

	envEvalBackend     = "EVAL_BACKEND_TOKEN"
	envEvalBackendFile = "EVAL_BACKEND_TOKEN_FILE"
	envRAGAPI          = "RAG_API_TOKEN"
	envRAGAPIFile      = "RAG_API_TOKEN_FILE"

	defaultGoldenPath   = "eval/testdata/golden_cases.json"
	defaultProfilesPath = "eval/testdata/profiles.json"
	defaultGeneratePath = "eval/testdata/golden_cases.local.json"
	caseTimeout         = 120 * time.Second
)

type options struct {
	mode             string
	userID           string
	backendTokenFile string
	ragAPITokenFile  string
	profileName      string
	profilesPath     string
	goldenPath       string
	addr             string
	reportPath       string
	dumpResultsPath  string
	baselinePath     string
	diffPath         string
	generate         bool
	generateOut      string
	generateFrom     string
	generateMax      int
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	opts := parseFlags()

	if opts.generate {
		since, err := time.Parse("2006-01-02", opts.generateFrom)
		if err != nil {
			logger.Error("invalid_generate_since", "value", opts.generateFrom, "error", err)
			os.Exit(1)
		}
		cfg := generateConfig{
			DSN:            os.Getenv(ragDBDSNEnv),
			OutputPath:     opts.generateOut,
			Since:          since,
			MaxCases:       opts.generateMax,
			RelevantPerCas: 5,
		}
		if err := runGenerate(context.Background(), cfg, logger); err != nil {
			logger.Error("generate_failed", "error", err)
			os.Exit(1)
		}
		return
	}

	if err := run(opts, logger); err != nil {
		logger.Error("eval_failed", "error", err)
		os.Exit(1)
	}
}

func parseFlags() options {
	var opts options
	flag.StringVar(&opts.mode, "mode", modeStreamChat, "evaluation mode: stream-chat or article-probe")
	flag.StringVar(&opts.userID, "user-id", evalUserID, "caller user ID sent as X-Alt-User-Id (stream-chat persists conversations under this user)")
	flag.StringVar(&opts.backendTokenFile, "backend-token-file", "",
		"path to a file containing the X-Alt-Backend-Token JWT (overrides "+envEvalBackendFile+" and "+envEvalBackend+")")
	flag.StringVar(&opts.ragAPITokenFile, "rag-api-token-file", "",
		"path to a file containing the RAG API bearer token for article-probe mode (overrides "+envRAGAPIFile+" and "+envRAGAPI+")")
	flag.StringVar(&opts.profileName, "profile", "baseline", "profile name to run, from the profiles file")
	flag.StringVar(&opts.profilesPath, "profiles", defaultProfilesPath, "path to the A/B profile definitions")
	flag.StringVar(&opts.goldenPath, "golden", defaultGoldenPath,
		"path to the golden case file; "+eval.GoldenCasesPathEnv+" overrides this default")
	flag.StringVar(&opts.addr, "addr", "", "Augur address; defaults to the profile's augur_addr")
	flag.StringVar(&opts.reportPath, "report", "",
		"write the JSON report here; empty prints only, because a report over the real corpus carries article titles and answers")
	flag.StringVar(&opts.dumpResultsPath, "dump-results", "",
		"write per-case stream-chat results as JSON here; empty writes nothing")
	flag.StringVar(&opts.baselinePath, "baseline", "", "report to diff this run against")
	flag.StringVar(&opts.diffPath, "diff", "", "write the A/B diff JSON here")
	flag.BoolVar(&opts.generate, "generate", false, "mine the live corpus into a local golden case file instead of running the eval")
	flag.StringVar(&opts.generateOut, "generate-out", defaultGeneratePath, "output path for -generate (kept out of version control)")
	flag.StringVar(&opts.generateFrom, "generate-since", "2026-01-01", "mine conversations from this date (YYYY-MM-DD)")
	flag.IntVar(&opts.generateMax, "generate-max", 60, "maximum number of cases to mine")
	flag.Parse()
	return opts
}

func run(opts options, logger *slog.Logger) error {
	mode := strings.TrimSpace(opts.mode)
	if mode == "" {
		mode = modeStreamChat
	}

	switch mode {
	case modeStreamChat:
		return runStreamChat(opts, logger)
	case modeArticleProbe:
		return runArticleProbe(opts, logger)
	default:
		return fmt.Errorf("unknown mode %q: expected %q or %q", mode, modeStreamChat, modeArticleProbe)
	}
}

func runStreamChat(opts options, logger *slog.Logger) error {
	backendToken, err := resolveToken(opts.backendTokenFile, envEvalBackendFile, envEvalBackend)
	if err != nil {
		return err
	}

	profiles, err := eval.LoadProfiles(opts.profilesPath)
	if err != nil {
		return err
	}
	profile, err := profiles.Select(opts.profileName)
	if err != nil {
		return err
	}
	if opts.addr != "" {
		profile.AugurAddr = opts.addr
	}

	goldenPath := eval.ResolveGoldenCasesPath(opts.goldenPath)
	cases, err := eval.LoadGoldenCases(goldenPath)
	if err != nil {
		return err
	}

	userID := effectiveUserID(opts.userID)
	if userID != evalUserID {
		logger.Warn("stream_chat_persists_conversations",
			"user_id", userID,
			"detail", "StreamChat persists conversations under this user_id; use -mode article-probe for non-persisting retrieval checks")
	}

	logger.Info("eval_started",
		"profile", profile.Name,
		"embedder_model", profile.Embedder.Model,
		"rerank_enabled", profile.Rerank.Enabled,
		"augur_addr", profile.AugurAddr,
		"golden_path", goldenPath,
		"cases", len(cases))

	// StreamChat is a long-lived response; the per-case context deadline bounds
	// it instead of a client-wide timeout.
	client := augurv2connect.NewAugurServiceClient(&http.Client{}, profile.AugurAddr)

	results := make(map[string]eval.EvalResult, len(cases))
	runs := make([]caseRun, 0, len(cases))
	for _, gc := range cases {
		cr := runCase(client, gc, userID, backendToken, logger)
		results[gc.ID] = cr.result
		runs = append(runs, cr)

		logger.Info("case_completed",
			"case_id", gc.ID,
			"category", gc.Category,
			"fallback", cr.result.IsFallback,
			"fallback_reason", cr.result.FallbackReason,
			"answer_runes", cr.result.AnswerLength,
			"citations", cr.result.CitationCount)
	}

	report := eval.RunOfflineEval(cases, results)
	report.Profile = profile.Summary()
	eval.PrintReport(report)

	if opts.reportPath != "" {
		if err := eval.SaveReport(report, opts.reportPath); err != nil {
			return err
		}
		logger.Info("report_saved", "path", opts.reportPath)
	}

	if opts.dumpResultsPath != "" {
		dumped := buildDumpedCases(cases, runs, report.Verdicts)
		if err := saveDumpResults(dumped, opts.dumpResultsPath); err != nil {
			return err
		}
		logger.Info("results_dumped", "path", opts.dumpResultsPath, "cases", len(dumped))
	}

	if opts.baselinePath != "" {
		baseline, err := eval.LoadReport(opts.baselinePath)
		if err != nil {
			return err
		}
		diff := eval.ComputeDiff(baseline, report)
		fmt.Print(diff.String())
		if opts.diffPath != "" {
			if err := eval.SaveDiff(diff, opts.diffPath); err != nil {
				return err
			}
			logger.Info("diff_saved", "path", opts.diffPath)
		}
	}

	return nil
}

type caseRun struct {
	result      eval.EvalResult
	wallSeconds float64
	ttftSeconds *float64
	errMsg      string
}

type dumpedCitation struct {
	Index     int    `json:"index"`
	ArticleID string `json:"article_id"`
}

type dumpedCase struct {
	CaseID              string           `json:"case_id"`
	Category            string           `json:"category"`
	Query               string           `json:"query"`
	Answer              string           `json:"answer"`
	Citations           []dumpedCitation `json:"citations"`
	RetrievedArticleIDs []string         `json:"retrieved_article_ids"`
	IntentClassified    string           `json:"intent_classified"`
	Fallback            bool             `json:"fallback"`
	Passed              bool             `json:"passed"`
	FailureReasons      []string         `json:"failure_reasons"`
	WallSeconds         float64          `json:"wall_seconds"`
	TTFTSeconds         *float64         `json:"ttft_seconds"`
	Error               string           `json:"error"`
}

func buildDumpedCases(cases []eval.GoldenCase, runs []caseRun, verdicts []eval.CaseVerdict) []dumpedCase {
	out := make([]dumpedCase, 0, len(cases))
	for i, gc := range cases {
		cr := runs[i]
		citations := make([]dumpedCitation, 0, len(cr.result.CitedArticleIDs))
		for idx, articleID := range cr.result.CitedArticleIDs {
			citations = append(citations, dumpedCitation{
				Index:     idx + 1,
				ArticleID: articleID,
			})
		}
		retrieved := cr.result.RetrievedArticleIDs
		if retrieved == nil {
			retrieved = []string{}
		}
		var (
			passed   bool
			failures = []string{}
		)
		if i < len(verdicts) {
			passed = verdicts[i].Passed
			if verdicts[i].Failures != nil {
				failures = verdicts[i].Failures
			}
		}
		out = append(out, dumpedCase{
			CaseID:              gc.ID,
			Category:            gc.Category,
			Query:               gc.Query,
			Answer:              cr.result.Answer,
			Citations:           citations,
			RetrievedArticleIDs: retrieved,
			IntentClassified:    cr.result.IntentClassified,
			Fallback:            cr.result.IsFallback,
			Passed:              passed,
			FailureReasons:      failures,
			WallSeconds:         cr.wallSeconds,
			TTFTSeconds:         cr.ttftSeconds,
			Error:               cr.errMsg,
		})
	}
	return out
}

func saveDumpResults(cases []dumpedCase, path string) error {
	data, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal dumped results: %w", err)
	}
	// Per-case dumps over the real corpus carry queries and generated answers,
	// so they are written owner-only.
	if err := os.WriteFile(path, append(data, '\n'), fsperm.SecretFile); err != nil {
		return fmt.Errorf("write dumped results %s: %w", path, err)
	}
	return nil
}

func runCase(client augurv2connect.AugurServiceClient, gc eval.GoldenCase, userID, backendToken string, logger *slog.Logger) caseRun {
	result := eval.EvalResult{CaseID: gc.ID}

	ctx, cancel := context.WithTimeout(context.Background(), caseTimeout)
	defer cancel()

	var msgs []*augurv2.ChatMessage

	for _, msg := range gc.ConversationHistory {
		msgs = append(msgs, &augurv2.ChatMessage{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	query := gc.Query
	if articleID := gc.EffectiveArticleID(); articleID != "" {
		var title string
		if gc.ArticleScope != nil {
			title = gc.ArticleScope.Title
		}
		query = eval.FormatArticleScopedQuery(articleID, title, gc.Query)
	}
	msgs = append(msgs, &augurv2.ChatMessage{
		Role:    "user",
		Content: query,
	})

	req := connect.NewRequest(&augurv2.StreamChatRequest{
		Messages: msgs,
	})
	// The handler rejects unauthenticated StreamChat calls (extractUserID).
	req.Header().Set("X-Alt-User-Id", userID)
	if backendToken != "" {
		req.Header().Set("X-Alt-Backend-Token", backendToken)
	}

	start := time.Now()
	stream, err := client.StreamChat(ctx, req)
	if err != nil {
		errMsg := redactSecrets(fmt.Sprintf("stream error: %v", err), backendToken)
		result.IsFallback = true
		result.FallbackReason = errMsg
		return caseRun{
			result:      result,
			wallSeconds: time.Since(start).Seconds(),
			errMsg:      errMsg,
		}
	}
	defer func() {
		if closeErr := stream.Close(); closeErr != nil {
			logger.Warn("stream_close_failed", "case_id", gc.ID, "error", closeErr)
		}
	}()

	var (
		fullAnswer  string
		ttftSeconds *float64
		errMsg      string
	)
	for stream.Receive() {
		resp := stream.Msg()
		switch resp.GetKind() {
		case "delta":
			delta := resp.GetDelta()
			if delta != "" {
				// Record TTFT on the first non-empty content delta; thinking events do not count.
				if ttftSeconds == nil {
					v := time.Since(start).Seconds()
					ttftSeconds = &v
				}
				fullAnswer += delta
			}
		case "done":
			if d := resp.GetDone(); d != nil {
				if d.GetAnswer() != "" {
					fullAnswer = d.GetAnswer()
				}
				for _, c := range d.GetCitations() {
					result.CitedTitles = append(result.CitedTitles, c.GetTitle())
					result.CitedArticleIDs = append(result.CitedArticleIDs, c.GetRefId())
				}
				result.CitationCount = len(d.GetCitations())
				result.IntentClassified = d.GetIntent()
			}
		case "meta":
			if m := resp.GetMeta(); m != nil {
				for _, c := range m.GetCitations() {
					result.RetrievedTitles = append(result.RetrievedTitles, c.GetTitle())
					result.RetrievedArticleIDs = append(result.RetrievedArticleIDs, c.GetRefId())
				}
			}
		case "fallback":
			code := resp.GetFallbackCode()
			if code != "" {
				result.IsFallback = true
				result.FallbackReason = code
			}
		case "error":
			msg := resp.GetErrorMessage()
			if msg != "" {
				result.IsFallback = true
				result.FallbackReason = msg
				errMsg = redactSecrets(msg, backendToken)
			}
		case "clarification":
			result.ClarificationAsked = true
		}
	}

	if err := stream.Err(); err != nil && !errors.Is(err, context.Canceled) {
		readErr := redactSecrets(fmt.Sprintf("stream read: %v", err), backendToken)
		if !result.IsFallback {
			result.IsFallback = true
			result.FallbackReason = readErr
		}
		if errMsg == "" {
			errMsg = readErr
		}
	}

	result.Answer = fullAnswer
	result.AnswerLength = utf8.RuneCountInString(fullAnswer)

	// StreamChat exposes the retrieval set in meta order only; the pre-rerank
	// ordering is not on the wire, so the rerank delta is measurable through the
	// in-process PipelineAdapter rather than this replay path.
	result.PreRerankArticleIDs = nil

	return caseRun{
		result:      result,
		wallSeconds: time.Since(start).Seconds(),
		ttftSeconds: ttftSeconds,
		errMsg:      errMsg,
	}
}
