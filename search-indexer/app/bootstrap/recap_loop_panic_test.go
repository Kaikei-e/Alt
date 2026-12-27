package bootstrap

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"search-indexer/domain"
	"search-indexer/usecase"
)

// panicOnceRecapRepo serves one recap, records every cursor it is asked for,
// and panics on the call whose number is panicOn.
type panicOnceRecapRepo struct {
	panicOn int
	cursors []string
}

func (r *panicOnceRecapRepo) GetIndexableGenres(_ context.Context, since string, _ int) ([]domain.RecapDocument, bool, error) {
	r.cursors = append(r.cursors, since)
	if len(r.cursors) == r.panicOn {
		panic("transient recap failure")
	}
	if since == "" {
		return []domain.RecapDocument{{ID: "job1__ai", JobID: "job1", ExecutedAt: "2026-08-22T00:00:05Z", Genre: "ai"}}, false, nil
	}
	return nil, false, nil
}

func TestRunRecapIndexLoop_RetriesFromTheSameCursorAfterAPanic(t *testing.T) {
	const indexed = "2026-08-22T00:00:05.000001Z"
	for _, tc := range []struct {
		name    string
		panicOn int
		want    []string
	}{
		{name: "no panic", want: []string{"", indexed, indexed}},
		{name: "panic in the backfill", panicOn: 1, want: []string{"", "", indexed}},
		{name: "panic in the incremental pass", panicOn: 2, want: []string{"", indexed, indexed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLogs(t, slog.LevelInfo)
			synctest.Test(t, func(t *testing.T) {
				repo := &panicOnceRecapRepo{panicOn: tc.panicOn}
				ctx, cancel := context.WithCancel(t.Context())
				go runRecapIndexLoop(ctx, usecase.NewIndexRecapsUsecase(repo, noopRecapSearchEngine{}))

				time.Sleep(time.Hour)
				synctest.Wait()
				cancel()
				synctest.Wait()

				if len(repo.cursors) < len(tc.want) || !slices.Equal(repo.cursors[:len(tc.want)], tc.want) {
					t.Fatalf("cursors requested in one hour = %q, want them to start with %q", repo.cursors, tc.want)
				}
			})
			if got := strings.Contains(buf.String(), "transient recap failure"); got != (tc.panicOn > 0) {
				t.Errorf("panic logged = %v, want %v", got, tc.panicOn > 0)
			}
		})
	}
}
