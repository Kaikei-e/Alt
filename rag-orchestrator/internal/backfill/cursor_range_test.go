package backfill

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	may1 = time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	may2 = may1.AddDate(0, 0, 1)
	may3 = may1.AddDate(0, 0, 2)
	may4 = may1.AddDate(0, 0, 3)

	oneArticleADay = []Article{
		testArticle("may4", may4.Add(time.Hour)),
		testArticle("may3", may3.Add(time.Hour)),
		testArticle("may2", may2.Add(time.Hour)),
		testArticle("may1", may1.Add(time.Hour)),
	}
)

type dates struct{ from, to time.Time }

func newRangeRunner(t *testing.T, cursorPath, orchestratorURL string, days dates) *Runner {
	t.Helper()
	runner := newTestRunner(t, cursorPath, orchestratorURL, oneArticleADay)
	runner.cfg.FromDate, runner.cfg.ToDate = days.from, days.to
	return runner
}

func TestRunner_RefusesARangeItsCursorWouldSkip(t *testing.T) {
	wholeTable := dates{}
	tests := map[string]struct{ first, second dates }{
		"a later day than the completed range": {dates{may1, may2}, dates{may4, may4}},
		"a day inside the completed range":     {dates{may1, may3}, dates{may2, may2}},
		"the completed range again":            {dates{may2, may3}, dates{may2, may3}},
		"a range that is only partly done":     {dates{may2, may3}, dates{may1, may4}},
		"a completed range without its end":    {dates{may1, may2}, dates{from: may1}},
		"the whole table twice":                {wholeTable, wholeTable},
		"a day after the whole table":          {wholeTable, dates{may4, may4}},
		"the whole table after a range":        {dates{may2, may3}, wholeTable},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			orch := newFakeOrchestrator()
			srv := httptest.NewServer(orch)
			defer srv.Close()
			cursorPath := filepath.Join(t.TempDir(), "cursor.json")
			require.NoError(t, newRangeRunner(t, cursorPath, srv.URL, tt.first).Run(context.Background()))
			require.NotEmpty(t, orch.indexedIDs())
			orch.forgetIndexed()

			err := newRangeRunner(t, cursorPath, srv.URL, tt.second).Run(context.Background())

			require.Error(t, err)
			assert.Contains(t, err.Error(), "backfill reset-cursor --cursor-file "+cursorPath)
			assert.Contains(t, err.Error(), "a new --cursor-file")
			assert.Empty(t, orch.indexedIDs())

			require.NoError(t, NewCursorManager(cursorPath).Reset())
			require.NoError(t, newRangeRunner(t, cursorPath, srv.URL, tt.second).Run(context.Background()))
			assert.NotEmpty(t, orch.indexedIDs(), "the remedy in the message must work")
		})
	}
}

func TestRunner_ResumesTheRangeThatWasInterrupted(t *testing.T) {
	ctx, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	orch := newFakeOrchestrator()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 3 {
			interrupt()
			http.Error(w, "too late", http.StatusServiceUnavailable)
			return
		}
		orch.ServeHTTP(w, r)
	}))
	defer srv.Close()
	cursorPath := filepath.Join(t.TempDir(), "cursor.json")
	allDays := dates{may1, may4}

	require.ErrorIs(t, newRangeRunner(t, cursorPath, srv.URL, allDays).Run(ctx), context.Canceled)
	require.Equal(t, []string{"may4", "may3"}, orch.indexedIDs())
	orch.forgetIndexed()

	require.NoError(t, newRangeRunner(t, cursorPath, srv.URL, allDays).Run(context.Background()))
	assert.Equal(t, []string{"may2", "may1"}, orch.indexedIDs())
}

func TestRunner_DryRunLeavesTheCursorAlone(t *testing.T) {
	cursorPath := filepath.Join(t.TempDir(), "cursor.json")
	runner := newRangeRunner(t, cursorPath, "", dates{may1, may4})
	runner.cfg.DryRun = true

	assert.Equal(t, map[string]int{"total_processed": 0, "total_dropped": 0, "total_failed": 0, "total_skipped": 4}, totals(t, runner))
	_, err := os.Stat(cursorPath)
	assert.ErrorIs(t, err, os.ErrNotExist, "the real run after it would skip every day")
}

func TestRunner_RefusesARangeThatEndsBeforeItStarts(t *testing.T) {
	runner := newRangeRunner(t, filepath.Join(t.TempDir(), "cursor.json"), "", dates{may4, may1})
	require.ErrorContains(t, runner.Run(context.Background()), "--from 2026-05-04 is after --to 2026-05-01")
}
