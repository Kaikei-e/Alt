package push_dispatch_usecase

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"alt/domain"
	"alt/orchestrator/port/push_dispatch_port"
)

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

func numbered(id string, attempts int) domain.PushDelivery {
	d := delivery(attempts)
	d.ID = id
	return d
}

func TestDispatchBatch_ALostLeaseIsWarnedAboutAndNotCounted(t *testing.T) {
	tests := []struct {
		name     string
		attempts int
		outcome  push_dispatch_port.SendOutcome
		result   string
	}{
		{name: "sent", attempts: 1, outcome: push_dispatch_port.SendOutcome{StatusCode: 201}, result: "sent"},
		{name: "released", attempts: 1, outcome: push_dispatch_port.SendOutcome{StatusCode: 503, Retryable: true}, result: "released"},
		{name: "budget spent", attempts: maxAttempts, outcome: push_dispatch_port.SendOutcome{StatusCode: 503, Retryable: true}, result: "dead"},
		{name: "rejected", attempts: 1, outcome: push_dispatch_port.SendOutcome{StatusCode: 400}, result: "dead"},
		{name: "gone", attempts: 1, outcome: push_dispatch_port.SendOutcome{StatusCode: 410, Gone: true}, result: "gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureSlog(t)
			deliveries := &fakeDeliveries{
				batch: []domain.PushDelivery{numbered("taken-over", tt.attempts), numbered("ours", tt.attempts)},
				lost:  map[string]bool{"taken-over": true},
			}

			stats, err := newUsecase(deliveries, &fakeSubscriptions{}, &fakeSender{outcome: tt.outcome}).DispatchBatch(context.Background(), 10)
			if err != nil {
				t.Fatalf("DispatchBatch: %v", err)
			}

			if got := stats.Sent + stats.Released + stats.Dead + stats.Gone; got != 1 {
				t.Fatalf("counted %d outcomes, want only the row that is still ours: %+v", got, stats)
			}
			if len(stats.Attempts) != 1 || stats.Attempts[0].Result != tt.result {
				t.Fatalf("attempts = %+v, want one %q", stats.Attempts, tt.result)
			}
			if got := strings.Count(logs.String(), "level=WARN msg=push_delivery_lease_lost delivery_id=taken-over"); got != 1 {
				t.Fatalf("lease-lost warnings = %d, want 1:\n%s", got, logs.String())
			}
			if strings.Contains(logs.String(), "level=ERROR") {
				t.Fatalf("a lost lease is not an error:\n%s", logs.String())
			}
		})
	}
}

func TestDispatchBatch_CancelledPassReleasesPastALostLease(t *testing.T) {
	captureSlog(t)
	deliveries := &fakeDeliveries{
		batch: []domain.PushDelivery{numbered("taken-over", 1), numbered("ours", 1)},
		lost:  map[string]bool{"taken-over": true},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stats, err := newUsecase(deliveries, &fakeSubscriptions{}, &fakeSender{err: errors.New("must not send")}).DispatchBatch(ctx, 10)
	if err != nil {
		t.Fatalf("DispatchBatch: %v", err)
	}
	if stats.Released != 1 || len(deliveries.released) != 1 || deliveries.released[0].deliveryID != "ours" {
		t.Fatalf("released = %+v (stats %+v), want only the row that is still ours", deliveries.released, stats)
	}
}
