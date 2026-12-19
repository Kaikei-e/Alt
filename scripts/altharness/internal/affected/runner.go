package affected

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"alt/scripts/altharness/internal/fsperm"
)

// TargetRunResult records one sequential ./scripts/lint/run.sh execution.
type TargetRunResult struct {
	Target   string  `json:"target"`
	ExitCode int     `json:"exit_code"`
	Seconds  float64 `json:"seconds"`
	Status   string  `json:"status"`
}

// RunEvidence is written to .harness/evidence/affected/<HEAD-sha>.json.
type RunEvidence struct {
	Head         string            `json:"head"`
	Dirty        bool              `json:"dirty"`
	Base         string            `json:"base"`
	MergeBase    string            `json:"merge_base"`
	ChangedFiles []string          `json:"changed_files"`
	Results      []TargetRunResult `json:"results"`
}

// ExecuteAffected runs ./scripts/lint/run.sh sequentially for each resolved target.
func ExecuteAffected(ctx context.Context, repoRoot string, res ResolveResult, stdout, stderr io.Writer) int {
	headSHA, dirty, err := HeadAndDirty(ctx, repoRoot)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return ExitBlocked
	}

	runScript := filepath.Join(repoRoot, "scripts", "lint", "run.sh")
	results := make([]TargetRunResult, 0, len(res.Targets))
	anyFailed := false

	for _, target := range res.Targets {
		_, _ = fmt.Fprintf(stdout, "==> [affected] ./scripts/lint/run.sh %s\n", target)
		start := time.Now()
		var captured bytes.Buffer
		cmd := exec.CommandContext(ctx, "bash", runScript, target)
		cmd.Dir = repoRoot
		cmd.Stdout = io.MultiWriter(stdout, &captured)
		cmd.Stderr = io.MultiWriter(stderr, &captured)

		runErr := cmd.Run()
		elapsed := math.Round(time.Since(start).Seconds()*100) / 100
		exitCode := 0
		status := "PASS"
		if runErr != nil {
			var ee *exec.ExitError
			if errors.As(runErr, &ee) {
				exitCode = ee.ExitCode()
			} else {
				exitCode = ExitBlocked
				_, _ = fmt.Fprintf(stderr, "BLOCKED: failed to run %s for %s: %v\n", runScript, target, runErr)
			}
			if exitCode == ExitBlocked || strings.Contains(captured.String(), "BLOCKED") {
				status = "BLOCKED"
			} else {
				status = "FAIL"
			}
			anyFailed = true
		}

		results = append(results, TargetRunResult{
			Target:   target,
			ExitCode: exitCode,
			Seconds:  elapsed,
			Status:   status,
		})
	}

	writeRunTable(stdout, results)

	ev := RunEvidence{
		Head:         headSHA,
		Dirty:        dirty,
		Base:         res.Base,
		MergeBase:    res.MergeBase,
		ChangedFiles: res.ChangedFiles,
		Results:      results,
	}
	if err := writeEvidence(repoRoot, headSHA, ev); err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: write evidence: %v\n", err)
		return ExitFail
	}

	if anyFailed {
		return ExitFail
	}
	return ExitOK
}

func writeRunTable(w io.Writer, results []TargetRunResult) {
	maxLen := len("target")
	for _, r := range results {
		if len(r.Target) > maxLen {
			maxLen = len(r.Target)
		}
	}
	_, _ = fmt.Fprintf(w, "\n%-*s | %4s | %7s | %s\n", maxLen, "target", "exit", "seconds", "status")
	_, _ = fmt.Fprintf(w, "%s-+------+---------+--------\n", strings.Repeat("-", maxLen))
	for _, r := range results {
		_, _ = fmt.Fprintf(w, "%-*s | %4d | %7.2f | %s\n", maxLen, r.Target, r.ExitCode, r.Seconds, r.Status)
	}
}

func writeEvidence(repoRoot, headSHA string, ev RunEvidence) error {
	dir := filepath.Join(repoRoot, filepath.FromSlash(EvidenceDirRel))
	if err := os.MkdirAll(dir, fsperm.Dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ev, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	outPath := filepath.Join(dir, headSHA+".json")
	return os.WriteFile(outPath, data, fsperm.File)
}
