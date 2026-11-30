package verifylive

import (
	"context"
	"fmt"
	"strings"

	"alt/scripts/altharness/internal/frontende2e"
)

func runFrontendE2EProbe(ctx context.Context, repoRoot string) (ProbeResult, string) {
	runRes := frontende2e.Execute(ctx, frontende2e.RunOptions{
		RepoRoot: repoRoot,
	})
	res := ProbeResult{
		Name:       "frontend-e2e",
		Service:    "alt-frontend-sv",
		OK:         runRes.OK,
		DurationMS: runRes.DurationMS,
		Error:      runRes.Error,
	}
	if runRes.Port > 0 {
		res.BindAddr = fmt.Sprintf("127.0.0.1:%d", runRes.Port)
	}
	if len(runRes.Specs) == 0 && runRes.OK {
		addCheck(&res, "impact-resolution", true, "no dirty frontend UI or managed Playwright E2E files to run")
		return res, runRes.Output
	}
	addCheck(&res, "impact-resolution", len(runRes.Specs) > 0, fmt.Sprintf("resolved %d spec(s) across project(s) [%s]", len(runRes.Specs), strings.Join(runRes.Projects, ", ")))
	addCheck(&res, "playwright-execution", runRes.OK, fmt.Sprintf("exit=%d cmd=%s", runRes.ExitCode, runRes.Command))
	if runRes.ReceiptPath != "" {
		addCheck(&res, "receipt-persisted", true, runRes.ReceiptPath)
	}
	return res, runRes.Output
}
