package feeds

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	feedsv2 "alt/gen/proto/alt/feeds/v2"

	"alt/orchestrator/usecase/fetch_feed_stats_usecase"
)

type recordingUnreadCountPort struct {
	since []time.Time
}

func (p *recordingUnreadCountPort) Execute(_ context.Context, since time.Time) (int, error) {
	p.since = append(p.since, since)
	return 42, nil
}

// getUnreadCount takes the JSON that the browser sends and decodes it as connect does.
func getUnreadCount(t *testing.T, body string) (*recordingUnreadCountPort, *connect.Response[feedsv2.GetUnreadCountResponse], error) {
	t.Helper()
	msg := &feedsv2.GetUnreadCountRequest{}
	require.NoError(t, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal([]byte(body), msg))

	port := &recordingUnreadCountPort{}
	handler := createTestHandler()
	handler.deps.TodayUnreadCount = fetch_feed_stats_usecase.NewTodayUnreadArticlesCountUsecase(port)

	resp, err := handler.GetUnreadCount(createAuthContext(), connect.NewRequest(msg))
	return port, resp, err
}

func TestGetUnreadCount_CountsFromTheReadersMidnight(t *testing.T) {
	tokyo := time.FixedZone("UTC+9", 9*60*60)
	now := time.Now().In(tokyo)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, tokyo)

	port, resp, err := getUnreadCount(t, `{"since":"`+midnight.UTC().Format(time.RFC3339)+`"}`)

	require.NoError(t, err)
	assert.Equal(t, int64(42), resp.Msg.GetCount())
	require.Len(t, port.since, 1)
	assert.True(t, midnight.Equal(port.since[0]), "counted from %s, want %s", port.since[0], midnight)
}

func TestGetUnreadCount_WithoutSinceCountsFromMidnightUTC(t *testing.T) {
	before := time.Now().UTC().Truncate(24 * time.Hour)
	port, _, err := getUnreadCount(t, `{}`)
	after := time.Now().UTC().Truncate(24 * time.Hour)

	require.NoError(t, err)
	require.Len(t, port.since, 1)
	assert.Contains(t, []time.Time{before, after}, port.since[0])
}

func TestGetUnreadCount_RejectsASinceThatIsNotToday(t *testing.T) {
	now := time.Now().UTC()
	for name, since := range map[string]time.Time{
		"three days ago":         now.Add(-72 * time.Hour),
		"a clock one hour ahead": now.Add(time.Hour),
		"the last year":          time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
	} {
		t.Run(name, func(t *testing.T) {
			port, _, err := getUnreadCount(t, `{"since":"`+since.Format(time.RFC3339)+`"}`)

			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			assert.Empty(t, port.since, "a rejected request must not reach the database")
		})
	}
}

func TestGetUnreadCount_AcceptsAClockOneMinuteAheadAtMidnight(t *testing.T) {
	since := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	port, _, err := getUnreadCount(t, `{"since":"`+since+`"}`)

	require.NoError(t, err)
	assert.Len(t, port.since, 1)
}
