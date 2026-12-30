package datahubapi

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	datahubv1 "alt/gen/proto/services/datahub/v1"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSourceUseUsecase struct {
	hosts []string
	err   error
}

func (f *fakeSourceUseUsecase) AIMaterialHosts(_ context.Context) ([]string, error) {
	return f.hosts, f.err
}

func TestWithSourceUse_PanicsOnNil(t *testing.T) {
	assert.Panics(t, func() {
		WithSourceUse(nil)
	})
}

func TestListAIMaterialHosts(t *testing.T) {
	t.Run("returns hosts from usecase", func(t *testing.T) {
		h := &Handler{logger: slog.New(slog.DiscardHandler)}
		WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"alpha.example.com", "beta.example.com"}})(h)

		resp, err := h.ListAIMaterialHosts(t.Context(), connect.NewRequest(&datahubv1.ListAIMaterialHostsRequest{}))
		require.NoError(t, err)
		assert.Equal(t, []string{"alpha.example.com", "beta.example.com"}, resp.Msg.GetHosts())
	})

	t.Run("returns internal error on usecase failure", func(t *testing.T) {
		h := &Handler{logger: slog.New(slog.DiscardHandler)}
		WithSourceUse(&fakeSourceUseUsecase{err: errors.New("load failed")})(h)

		_, err := h.ListAIMaterialHosts(t.Context(), connect.NewRequest(&datahubv1.ListAIMaterialHostsRequest{}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	})

	t.Run("panics when unwired", func(t *testing.T) {
		h := &Handler{logger: slog.New(slog.DiscardHandler)}
		assert.Panics(t, func() {
			_, _ = h.ListAIMaterialHosts(t.Context(), connect.NewRequest(&datahubv1.ListAIMaterialHostsRequest{}))
		})
	})
}
