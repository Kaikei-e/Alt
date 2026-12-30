package usecase

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"rag-orchestrator/internal/domain"
)

const (
	defaultAIMaterialSyncInterval = 5 * time.Minute
	aiMaterialSyncRetryDelay      = 15 * time.Second
)

// AIMaterialSyncObserver records the outcome of each AI-material host sync.
type AIMaterialSyncObserver interface {
	RecordHostsReceived(count int)
	RecordSyncSuccess(at time.Time)
}

// AIMaterialSyncer periodically mirrors allowed hosts from alt-data-hub into rag_documents.ai_material.
type AIMaterialSyncer struct {
	client   domain.AIMaterialHostsClient
	repo     domain.AIMaterialSyncRepository
	interval time.Duration
	observer AIMaterialSyncObserver
	logger   *slog.Logger

	mu      sync.Mutex
	cancel  context.CancelFunc
	stopped chan struct{}
	started bool
}

// NewAIMaterialSyncer constructs an AIMaterialSyncer and panics on missing dependencies.
func NewAIMaterialSyncer(
	client domain.AIMaterialHostsClient,
	repo domain.AIMaterialSyncRepository,
	interval time.Duration,
	observer AIMaterialSyncObserver,
	logger *slog.Logger,
) *AIMaterialSyncer {
	if client == nil {
		panic("NewAIMaterialSyncer: client must not be nil")
	}
	if repo == nil {
		panic("NewAIMaterialSyncer: repo must not be nil")
	}
	if observer == nil {
		panic("NewAIMaterialSyncer: observer must not be nil")
	}
	if logger == nil {
		panic("NewAIMaterialSyncer: logger must not be nil")
	}
	if interval <= 0 {
		interval = defaultAIMaterialSyncInterval
	}
	return &AIMaterialSyncer{
		client:   client,
		repo:     repo,
		interval: interval,
		observer: observer,
		logger:   logger,
	}
}

func normalizeSyncHosts(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if norm := strings.ToLower(strings.TrimSpace(h)); norm != "" {
			out = append(out, norm)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// SyncOnce fetches the host list and updates changed rows; errors or empty lists leave existing values intact.
func (s *AIMaterialSyncer) SyncOnce(ctx context.Context) error {
	hosts, err := s.client.ListAIMaterialHosts(ctx)
	if err != nil {
		s.logger.Warn("ai_material_hosts_sync_skipped",
			slog.String("reason", "rpc_error"),
			slog.String("error", err.Error()))
		return err
	}

	normalized := normalizeSyncHosts(hosts)
	s.observer.RecordHostsReceived(len(normalized))
	if len(normalized) == 0 {
		s.logger.Warn("ai_material_hosts_sync_skipped",
			slog.String("reason", "empty_host_list"))
		return nil
	}

	changed, err := s.repo.SyncAIMaterialHosts(ctx, normalized)
	if err != nil {
		s.logger.Warn("ai_material_hosts_sync_failed",
			slog.Int("host_count", len(normalized)),
			slog.String("error", err.Error()))
		return err
	}

	s.observer.RecordSyncSuccess(time.Now())
	s.logger.Info("ai_material_hosts_synced",
		slog.Int("host_count", len(normalized)),
		slog.Int64("changed_rows", changed))
	return nil
}

// Start runs one sync immediately and repeats on the configured interval until Stop or ctx cancellation.
func (s *AIMaterialSyncer) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	s.cancel = cancel
	s.stopped = stopped
	s.started = true
	s.mu.Unlock()

	s.logger.Info("ai_material_syncer_enabled", slog.Duration("interval", s.interval))

	go func() {
		defer close(stopped)
		for {
			wait := s.interval
			if err := s.SyncOnce(loopCtx); err != nil {
				wait = min(wait, aiMaterialSyncRetryDelay)
			}
			select {
			case <-loopCtx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
}

// Stop cancels the sync loop and waits for it to exit.
func (s *AIMaterialSyncer) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	cancel := s.cancel
	stopped := s.stopped
	s.started = false
	s.mu.Unlock()

	cancel()
	<-stopped
}
