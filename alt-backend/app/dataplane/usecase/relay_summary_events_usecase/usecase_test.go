package relay_summary_events_usecase

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"alt/domain"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	errDown = errors.New("connection refused")
	savedAt = time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC)
	reader  = uuid.MustParse("00000000-0000-0000-0000-000000000001")
)

// world is the state that outlives a crash: the versions table and an event
// log that keeps the first event per dedupe key, like the real one. Every
// outside call goes through step, so a test can stop the process at any call.
type world struct {
	owed       []domain.OwedSummaryVersion
	settled    map[uuid.UUID]bool
	superseded map[uuid.UUID]uuid.UUID
	log        []domain.KnowledgeEvent
	keys       map[string]bool

	calls     int
	failAt    int
	refuseFor func(domain.KnowledgeEvent) error
}

func newWorld(owed ...domain.OwedSummaryVersion) *world {
	return &world{owed: owed, settled: map[uuid.UUID]bool{}, superseded: map[uuid.UUID]uuid.UUID{}, keys: map[string]bool{}}
}

func (w *world) step() error {
	w.calls++
	if w.calls == w.failAt {
		return errDown
	}
	return nil
}

func (w *world) ListOwedSummaryVersions(_ context.Context, limit int) ([]domain.OwedSummaryVersion, error) {
	if err := w.step(); err != nil {
		return nil, err
	}
	var out []domain.OwedSummaryVersion
	for _, v := range w.owed {
		if !w.settled[v.SummaryVersionID] && len(out) < limit {
			out = append(out, v)
		}
	}
	return out, nil
}

func (w *world) SettleSummaryVersionEvent(_ context.Context, id uuid.UUID) error {
	if err := w.step(); err != nil {
		return err
	}
	w.settled[id] = true
	return nil
}

func (w *world) MarkSummaryVersionSuperseded(_ context.Context, articleID, newID, _ uuid.UUID) (*domain.SummaryVersion, error) {
	if err := w.step(); err != nil {
		return nil, err
	}
	w.superseded[articleID] = newID
	return nil, nil
}

func (w *world) AppendKnowledgeEvent(_ context.Context, e domain.KnowledgeEvent) (int64, error) {
	if w.refuseFor != nil {
		if err := w.refuseFor(e); err != nil {
			return 0, err
		}
	}
	if err := w.step(); err != nil {
		return 0, err
	}
	if w.keys[e.DedupeKey] {
		return 0, nil
	}
	w.keys[e.DedupeKey] = true
	w.log = append(w.log, e)
	return int64(len(w.log)), nil
}

func (w *world) relay() *Usecase { return NewUsecase(w, w, w) }

func (w *world) eventTypes() []string {
	var types []string
	for _, e := range w.log {
		types = append(types, e.EventType)
	}
	return types
}

func owedVersion(text string) domain.OwedSummaryVersion {
	return domain.OwedSummaryVersion{
		SummaryVersion: domain.SummaryVersion{
			SummaryVersionID: uuid.New(),
			ArticleID:        uuid.New(),
			UserID:           reader,
			GeneratedAt:      savedAt,
			Model:            "example-model",
			SummaryText:      text,
			ArticleTitle:     "Example article",
		},
		SavedText: text,
	}
}

func payloadOf(t *testing.T, e domain.KnowledgeEvent) map[string]any {
	t.Helper()
	var p map[string]any
	require.NoError(t, json.Unmarshal(e.Payload, &p))
	return p
}

func TestRelayOnce_SendsTheFirstVersionOfASummary(t *testing.T) {
	v := owedVersion("Example summary.")
	w := newWorld(v)

	result, err := w.relay().RelayOnce(t.Context())

	require.NoError(t, err)
	assert.Equal(t, Result{Settled: 1}, result)
	assert.True(t, w.settled[v.SummaryVersionID])
	require.Equal(t, []string{domain.EventSummaryVersionCreated}, w.eventTypes())

	e := w.log[0]
	assert.Equal(t, savedAt, e.OccurredAt, "the fact happened when the summary was made, not when it was sent")
	assert.Equal(t, "SummaryVersionCreated:"+v.SummaryVersionID.String(), e.DedupeKey)
	assert.Equal(t, v.ArticleID.String(), e.AggregateID)
	assert.Equal(t, reader, e.TenantID)
	require.NotNil(t, e.UserID)
	assert.Equal(t, reader, *e.UserID)
	p := payloadOf(t, e)
	assert.Equal(t, "Example summary.", p["summary_text"])
	assert.Equal(t, "Example article", p["article_title"])
	assert.Equal(t, v.SummaryVersionID.String(), p["summary_version_id"])
}

func TestRelayOnce_AnnouncesTheReplacedVersion(t *testing.T) {
	v := owedVersion("New summary.")
	old := domain.SummaryVersion{SummaryVersionID: uuid.New(), SummaryText: strings.Repeat("古い要約", 100)}
	v.Previous = &old
	w := newWorld(v)

	_, err := w.relay().RelayOnce(t.Context())

	require.NoError(t, err)
	require.Equal(t, []string{domain.EventSummaryVersionCreated, domain.EventSummarySuperseded}, w.eventTypes())
	assert.Equal(t, v.SummaryVersionID, w.superseded[v.ArticleID])

	e := w.log[1]
	assert.Equal(t, savedAt, e.OccurredAt)
	assert.Equal(t, "SummarySuperseded:"+v.SummaryVersionID.String(), e.DedupeKey)
	p := payloadOf(t, e)
	assert.Equal(t, v.SummaryVersionID.String(), p["new_summary_version_id"])
	assert.Equal(t, old.SummaryVersionID.String(), p["old_summary_version_id"])
	excerpt, ok := p["previous_summary_excerpt"].(string)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(excerpt, "古い要約"))
	assert.Less(t, len([]rune(excerpt)), 210)
}

func TestRelayOnce_KeepsTryingThroughAnOutageOfAnyLength(t *testing.T) {
	v := owedVersion("Example summary.")
	w := newWorld(v)
	w.refuseFor = func(domain.KnowledgeEvent) error { return errDown }

	for range 500 {
		result, err := w.relay().RelayOnce(t.Context())
		require.ErrorIs(t, err, errDown)
		require.Equal(t, Result{Failed: 1}, result)
	}
	require.False(t, w.settled[v.SummaryVersionID])

	w.refuseFor = nil
	_, err := w.relay().RelayOnce(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []string{domain.EventSummaryVersionCreated}, w.eventTypes())
	assert.True(t, w.settled[v.SummaryVersionID])
}

func TestRelayOnce_ConvergesAfterACrashAtAnyCall(t *testing.T) {
	build := func() *world {
		v := owedVersion("New summary.")
		v.Previous = &domain.SummaryVersion{SummaryVersionID: uuid.New(), SummaryText: "Old summary."}
		return newWorld(v)
	}
	clean := build()
	_, err := clean.relay().RelayOnce(t.Context())
	require.NoError(t, err)

	for call := 1; call <= clean.calls; call++ {
		w := build()
		w.failAt = call
		_, err := w.relay().RelayOnce(t.Context())
		require.Errorf(t, err, "call %d", call)

		_, err = w.relay().RelayOnce(t.Context())

		require.NoErrorf(t, err, "call %d", call)
		assert.Equalf(t, clean.eventTypes(), w.eventTypes(), "call %d", call)
		assert.Lenf(t, w.settled, 1, "call %d", call)
		assert.Lenf(t, w.superseded, 1, "call %d", call)
	}
}

// Quality control replaces a rejected summary with a placeholder. The rejected
// text must not come back to the reader through a late event.
func TestRelayOnce_SettlesARejectedSummaryWithoutSendingIt(t *testing.T) {
	v := owedVersion("Rejected summary.")
	v.SavedText = "品質基準を満たす要約を生成できなかったため要約できませんでした。"
	w := newWorld(v)

	result, err := w.relay().RelayOnce(t.Context())

	require.NoError(t, err)
	assert.Equal(t, Result{Settled: 1}, result)
	assert.Empty(t, w.log)
	assert.True(t, w.settled[v.SummaryVersionID])
}

func TestRelayOnce_OneRefusedVersionDoesNotHoldBackTheOthers(t *testing.T) {
	refused, fine := owedVersion("Refused."), owedVersion("Fine.")
	w := newWorld(refused, fine)
	w.refuseFor = func(e domain.KnowledgeEvent) error {
		if e.AggregateID == refused.ArticleID.String() {
			return errors.New("invalid argument")
		}
		return nil
	}

	result, err := w.relay().RelayOnce(t.Context())

	require.ErrorContains(t, err, "invalid argument")
	assert.Equal(t, Result{Settled: 1, Failed: 1}, result)
	assert.True(t, w.settled[fine.SummaryVersionID])
	assert.False(t, w.settled[refused.SummaryVersionID])
}

func TestNewUsecase_PanicsWhenADependencyIsMissing(t *testing.T) {
	w := newWorld()
	assert.Panics(t, func() { NewUsecase(nil, w, w) })
	assert.Panics(t, func() { NewUsecase(w, nil, w) })
	assert.Panics(t, func() { NewUsecase(w, w, nil) })
}
