package usecase_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"rag-orchestrator/internal/usecase"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAIMaterialHostsClient struct {
	mu    sync.Mutex
	hosts []string
	err   error
	calls int
	ch    chan struct{}
}

func (f *fakeAIMaterialHostsClient) ListAIMaterialHosts(_ context.Context) ([]string, error) {
	f.mu.Lock()
	f.calls++
	hosts := append([]string(nil), f.hosts...)
	err := f.err
	ch := f.ch
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if err != nil {
		return nil, err
	}
	return hosts, nil
}

type fakeAIMaterialSyncRepo struct {
	mu      sync.Mutex
	calls   int
	last    []string
	changed int64
	err     error
}

func (f *fakeAIMaterialSyncRepo) SyncAIMaterialHosts(_ context.Context, hosts []string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.last = append([]string(nil), hosts...)
	if f.err != nil {
		return 0, f.err
	}
	return f.changed, nil
}

func TestNewAIMaterialSyncer_PanicsOnNilDeps(t *testing.T) {
	client := &fakeAIMaterialHostsClient{}
	repo := &fakeAIMaterialSyncRepo{}
	logger := slog.New(slog.DiscardHandler)

	assert.Panics(t, func() {
		usecase.NewAIMaterialSyncer(nil, repo, time.Minute, logger)
	})
	assert.Panics(t, func() {
		usecase.NewAIMaterialSyncer(client, nil, time.Minute, logger)
	})
	assert.Panics(t, func() {
		usecase.NewAIMaterialSyncer(client, repo, time.Minute, nil)
	})
}

func TestAIMaterialSyncer_SyncOnce_UpdatesAndLogsInfo(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	client := &fakeAIMaterialHostsClient{
		hosts: []string{"Example.COM", " news.example.org ", "example.com", ""},
	}
	repo := &fakeAIMaterialSyncRepo{changed: 3}

	syncer := usecase.NewAIMaterialSyncer(client, repo, 5*time.Minute, logger)
	err := syncer.SyncOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, repo.calls)
	assert.Equal(t, []string{"example.com", "news.example.org"}, repo.last)
	assert.Contains(t, buf.String(), `"level":"INFO"`)
	assert.Contains(t, buf.String(), `"host_count":2`)
	assert.Contains(t, buf.String(), `"changed_rows":3`)
}

func TestAIMaterialSyncer_SyncOnce_EmptyListKeepsValuesAndLogsWarn(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	client := &fakeAIMaterialHostsClient{hosts: []string{"", "   "}}
	repo := &fakeAIMaterialSyncRepo{changed: 99}

	syncer := usecase.NewAIMaterialSyncer(client, repo, 5*time.Minute, logger)
	err := syncer.SyncOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 0, repo.calls)
	assert.Contains(t, buf.String(), `"level":"WARN"`)
}

func TestAIMaterialSyncer_SyncOnce_RPCErrorKeepsValuesAndLogsWarn(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	wantErr := errors.New("rpc down")
	client := &fakeAIMaterialHostsClient{err: wantErr}
	repo := &fakeAIMaterialSyncRepo{changed: 99}

	syncer := usecase.NewAIMaterialSyncer(client, repo, 5*time.Minute, logger)
	err := syncer.SyncOnce(context.Background())

	require.ErrorIs(t, err, wantErr)
	assert.Equal(t, 0, repo.calls)
	assert.Contains(t, buf.String(), `"level":"WARN"`)
}

func TestAIMaterialSyncer_SyncOnce_RepoErrorPropagates(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	wantErr := errors.New("db write failed")
	client := &fakeAIMaterialHostsClient{hosts: []string{"example.com"}}
	repo := &fakeAIMaterialSyncRepo{err: wantErr}

	syncer := usecase.NewAIMaterialSyncer(client, repo, 5*time.Minute, logger)
	err := syncer.SyncOnce(context.Background())

	require.ErrorIs(t, err, wantErr)
}

func TestAIMaterialSyncer_StartRunsImmediatelyAndStopsCleanly(t *testing.T) {
	ch := make(chan struct{}, 2)
	client := &fakeAIMaterialHostsClient{hosts: []string{"example.com"}, ch: ch}
	repo := &fakeAIMaterialSyncRepo{changed: 1}
	logger := slog.New(slog.DiscardHandler)

	syncer := usecase.NewAIMaterialSyncer(client, repo, time.Hour, logger)
	syncer.Start(context.Background())

	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("expected immediate sync on Start")
	}

	done := make(chan struct{})
	go func() {
		syncer.Stop()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("expected Stop to return cleanly")
	}

	syncer.Stop()
}

func TestAIMaterialSyncer_RetriesSoonAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeAIMaterialHostsClient{err: errors.New("unavailable")}
		repo := &fakeAIMaterialSyncRepo{changed: 1}
		syncer := usecase.NewAIMaterialSyncer(client, repo, time.Hour, slog.New(slog.DiscardHandler))
		syncer.Start(t.Context())
		defer syncer.Stop()

		synctest.Wait()
		client.mu.Lock()
		client.err = nil
		client.hosts = []string{"example.com"}
		client.mu.Unlock()

		time.Sleep(time.Minute)
		synctest.Wait()

		repo.mu.Lock()
		defer repo.mu.Unlock()
		assert.Equal(t, 1, repo.calls)
	})
}
