package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"rag-orchestrator/internal/fsperm"
)

// ArticleProbeResult records the retrieval outcome for one article-probe case.
type ArticleProbeResult struct {
	CaseID            string `json:"case_id"`
	ArticleID         string `json:"article_id"`
	ExpectedSubstring string `json:"expected_substring"`
	Hit               bool   `json:"hit"`
	Position          int    `json:"position"`
	ContextCount      int    `json:"context_count"`
	Error             string `json:"error,omitempty"`
}

// ArticleProbeReport aggregates retrieval probe outcomes across cases.
type ArticleProbeReport struct {
	Timestamp      string               `json:"timestamp"`
	Addr           string               `json:"addr,omitempty"`
	TotalCases     int                  `json:"total_cases"`
	HitCount       int                  `json:"hit_count"`
	MissCount      int                  `json:"miss_count"`
	ErrorCount     int                  `json:"error_count"`
	ContextHitRate float64              `json:"context_hit_rate"`
	MeanPosition   float64              `json:"mean_position"`
	Results        []ArticleProbeResult `json:"results"`
}

// FormatArticleScopedQuery wraps a question in the article-scoped envelope
// expected by usecase.ParseQueryIntent and produced by the frontend entry point.
func FormatArticleScopedQuery(articleID, title, question string) string {
	trimmedID := strings.TrimSpace(articleID)
	trimmedTitle := strings.TrimSpace(title)
	trimmedQuestion := strings.TrimSpace(question)
	if trimmedID == "" {
		return trimmedQuestion
	}
	if trimmedTitle == "" {
		return fmt.Sprintf("Regarding the article: [articleId: %s]\n\nQuestion:\n%s", trimmedID, trimmedQuestion)
	}
	return fmt.Sprintf("Regarding the article: %s [articleId: %s]\n\nQuestion:\n%s", trimmedTitle, trimmedID, trimmedQuestion)
}

// EvaluateArticleProbeContexts checks whether any retrieved chunk contains the
// case's expected substring and records its 1-based first match position.
func EvaluateArticleProbeContexts(gc GoldenCase, contexts []string) ArticleProbeResult {
	res := ArticleProbeResult{
		CaseID:            gc.ID,
		ArticleID:         gc.EffectiveArticleID(),
		ExpectedSubstring: gc.ExpectedSubstring,
		ContextCount:      len(contexts),
	}
	if gc.ExpectedSubstring == "" {
		return res
	}
	for i, text := range contexts {
		if strings.Contains(text, gc.ExpectedSubstring) {
			res.Hit = true
			res.Position = i + 1
			return res
		}
	}
	return res
}

// SummarizeArticleProbe computes aggregate hit rate and mean hit position.
func SummarizeArticleProbe(results []ArticleProbeResult) ArticleProbeReport {
	copied := make([]ArticleProbeResult, len(results))
	copy(copied, results)

	report := ArticleProbeReport{
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		TotalCases: len(copied),
		Results:    copied,
	}

	var positionSum int
	for _, r := range copied {
		switch {
		case r.Error != "":
			report.ErrorCount++
		case r.Hit:
			report.HitCount++
			positionSum += r.Position
		default:
			report.MissCount++
		}
	}

	if report.TotalCases > 0 {
		report.ContextHitRate = float64(report.HitCount) / float64(report.TotalCases)
	}
	if report.HitCount > 0 {
		report.MeanPosition = float64(positionSum) / float64(report.HitCount)
	}

	return report
}

// FormatArticleProbeReport renders an article probe report for terminal output.
func FormatArticleProbeReport(report ArticleProbeReport) string {
	var sb strings.Builder
	sb.WriteString("=== Augur Article Probe Report ===\n")
	fmt.Fprintf(&sb, "Timestamp:        %s\n", report.Timestamp)
	if report.Addr != "" {
		fmt.Fprintf(&sb, "Target:           %s\n", report.Addr)
	}
	fmt.Fprintf(&sb, "Cases:            %d (hit=%d miss=%d error=%d)\n",
		report.TotalCases, report.HitCount, report.MissCount, report.ErrorCount)
	fmt.Fprintf(&sb, "Context Hit Rate: %.3f\n", report.ContextHitRate)
	fmt.Fprintf(&sb, "Mean Position:    %.2f\n", report.MeanPosition)

	if len(report.Results) > 0 {
		sb.WriteString("\n--- Per-Case Results ---\n")
		for _, r := range report.Results {
			switch {
			case r.Error != "":
				fmt.Fprintf(&sb, "  ERR  %-36s article=%s err=%s\n", r.CaseID, r.ArticleID, r.Error)
			case r.Hit:
				fmt.Fprintf(&sb, "  HIT  %-36s pos=%d/%d\n", r.CaseID, r.Position, r.ContextCount)
			default:
				fmt.Fprintf(&sb, "  MISS %-36s contexts=%d\n", r.CaseID, r.ContextCount)
			}
		}
	}
	sb.WriteString("\n")
	return sb.String()
}

// SaveArticleProbeReport writes an article probe report as owner-only JSON.
func SaveArticleProbeReport(report ArticleProbeReport, path string) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal article probe report: %w", err)
	}
	if err := os.WriteFile(path, data, fsperm.SecretFile); err != nil {
		return fmt.Errorf("write article probe report %s: %w", path, err)
	}
	return nil
}
