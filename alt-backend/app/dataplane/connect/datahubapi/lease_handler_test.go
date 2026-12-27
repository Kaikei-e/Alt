package datahubapi

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"alt/dataplane/usecase/outbox_usecase"
	"alt/dataplane/usecase/push_delivery_usecase"
	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"
)

// leasePorts answers every closing write with err and records the mark it got.
type leasePorts struct {
	fakePushDeliveryPort
	err     error
	lease   time.Time
	attempt int
}

type leaseOutboxPort struct {
	*fakeOutboxPort
	*leasePorts
}

func (p leaseOutboxPort) MarkProcessed(_ context.Context, _ string, lease time.Time, _ domain.OutboxEventStatus, _ string) error {
	p.lease = lease
	return p.err
}

func (p leaseOutboxPort) Release(_ context.Context, _ string, lease time.Time) error {
	p.lease = lease
	return p.err
}

func (p *leasePorts) MarkSent(_ context.Context, _ string, attempt, _ int) error {
	p.attempt = attempt
	return p.err
}

func (p *leasePorts) Release(_ context.Context, _ string, attempt int, _ time.Time, _ string) error {
	p.attempt = attempt
	return p.err
}

func (p *leasePorts) MarkDead(_ context.Context, _ string, attempt, _ int, _ string) error {
	p.attempt = attempt
	return p.err
}

// Every procedure that closes a claimed row takes the caller's mark, says so
// when the row is another worker's now, and reports a caller that sent none.
func TestClosingAClaimedRow(t *testing.T) {
	lease := time.Date(2026, 7, 31, 0, 15, 0, 123456000, time.UTC)
	const attempt = 2

	outboxCalls := map[string]func(*Handler, *timestamppb.Timestamp) error{
		"MarkOutboxProcessed": func(h *Handler, mark *timestamppb.Timestamp) error {
			_, err := h.MarkOutboxProcessed(t.Context(), connect.NewRequest(&datahubv1.MarkOutboxProcessedRequest{
				Id: "e1", Status: datahubv1.OutboxEventStatus_OUTBOX_EVENT_STATUS_PROCESSED, LeaseExpiresAt: mark,
			}))
			return err
		},
		"ReleaseOutboxEvent": func(h *Handler, mark *timestamppb.Timestamp) error {
			_, err := h.ReleaseOutboxEvent(t.Context(), connect.NewRequest(&datahubv1.ReleaseOutboxEventRequest{
				Id: "e1", LeaseExpiresAt: mark,
			}))
			return err
		},
	}
	pushCalls := map[string]func(*Handler, int32) error{
		"MarkNotificationSent": func(h *Handler, mark int32) error {
			_, err := h.MarkNotificationSent(t.Context(), connect.NewRequest(&datahubv1.MarkNotificationSentRequest{
				Id: "d1", StatusCode: 201, Attempt: mark,
			}))
			return err
		},
		"ReleaseNotification": func(h *Handler, mark int32) error {
			_, err := h.ReleaseNotification(t.Context(), connect.NewRequest(&datahubv1.ReleaseNotificationRequest{
				Id: "d1", NextAttemptAt: timestamppb.New(lease), Attempt: mark,
			}))
			return err
		},
		"MarkNotificationDead": func(h *Handler, mark int32) error {
			_, err := h.MarkNotificationDead(t.Context(), connect.NewRequest(&datahubv1.MarkNotificationDeadRequest{
				Id: "d1", StatusCode: 400, Attempt: mark,
			}))
			return err
		},
	}
	calls := map[string]func(h *Handler, named bool) error{}
	for name, call := range outboxCalls {
		calls[name] = func(h *Handler, named bool) error {
			if named {
				return call(h, timestamppb.New(lease))
			}
			return call(h, nil)
		}
	}
	for name, call := range pushCalls {
		calls[name] = func(h *Handler, named bool) error {
			if named {
				return call(h, attempt)
			}
			return call(h, 0)
		}
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ports := &leasePorts{}
			var logs bytes.Buffer
			h := newTestHandler(func(h *Handler) {
				h.outboxUsecase = outbox_usecase.NewOutboxUsecase(leaseOutboxPort{leasePorts: ports})
				h.pushDeliveries = push_delivery_usecase.NewPushDeliveryUsecase(ports)
				h.logger = slog.New(slog.NewTextHandler(&logs, nil))
			})

			require.NoError(t, call(h, true))
			assert.True(t, ports.lease.Equal(lease) || ports.attempt == attempt, "the mark must reach the port unchanged")
			assert.Empty(t, logs.String())

			ports.err = fmt.Errorf("close row: %w", domain.ErrLeaseLost)
			assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(call(h, true)))
			assert.Empty(t, logs.String(), "the caller reports a lost lease; it is not this service's error")

			ports.err = nil
			require.NoError(t, call(h, false), "a caller built before claims were named must not be refused")
			assert.Contains(t, logs.String(), "level=WARN")
			assert.Contains(t, logs.String(), "procedure="+name)
		})
	}
}

func TestClaimOutboxBatch_HandsOutTheLease(t *testing.T) {
	lease := time.Date(2026, 7, 31, 0, 15, 0, 123456000, time.UTC)
	h, _ := newMediaHandler(mediaFakes{outbox: &fakeOutboxPort{claimed: []domain.OutboxEvent{
		{ID: "e1", Status: domain.OutboxProcessing, LeaseExpiresAt: lease},
	}}})

	resp, err := h.ClaimOutboxBatch(t.Context(), connect.NewRequest(&datahubv1.ClaimOutboxBatchRequest{Limit: 1}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.GetEvents(), 1)
	assert.True(t, resp.Msg.GetEvents()[0].GetLeaseExpiresAt().AsTime().Equal(lease))
}
