package datahub_capability_gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"alt/domain"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubFeedLinkDriver struct {
	feedLinkDriver
	ids         map[string]string
	registerErr map[string]error
	lookupErr   map[string]error
	subErr      map[uuid.UUID]error
	subscribed  []uuid.UUID
	subUserIDs  []uuid.UUID
}

func (s *stubFeedLinkDriver) RegisterRSSFeedLink(_ context.Context, link string) error {
	if err, ok := s.registerErr[link]; ok {
		return err
	}
	if _, exists := s.ids[link]; !exists {
		s.ids[link] = uuid.NewSHA1(uuid.NameSpaceURL, []byte(link)).String()
	}
	return nil
}

func (s *stubFeedLinkDriver) FetchFeedLinkIDByURL(_ context.Context, feedURL string) (*string, error) {
	if err, ok := s.lookupErr[feedURL]; ok {
		return nil, err
	}
	id, ok := s.ids[feedURL]
	if !ok {
		return nil, nil
	}
	return &id, nil
}

func (s *stubFeedLinkDriver) InsertSubscription(_ context.Context, userID uuid.UUID, feedLinkID uuid.UUID) error {
	if err, ok := s.subErr[feedLinkID]; ok {
		return err
	}
	s.subUserIDs = append(s.subUserIDs, userID)
	s.subscribed = append(s.subscribed, feedLinkID)
	return nil
}

func feedLinkUserCtx(userID uuid.UUID) context.Context {
	return domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "reader@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
}

func TestFeedLinkGateway_BulkRegister_RequiresUser(t *testing.T) {
	drv := &stubFeedLinkDriver{ids: map[string]string{}}
	gw := &FeedLinkGateway{db: drv}

	_, _, _, err := gw.BulkRegister(context.Background(), []string{"https://example.com/a.xml"})
	require.Error(t, err)
	assert.Empty(t, drv.subscribed)
}

func TestFeedLinkGateway_BulkRegister_SubscribesNewAndExistingAndCountsSubFailureOnlyAsFailed(t *testing.T) {
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	existingID := uuid.MustParse("aaaaaaaa-1111-4111-8111-111111111111")
	existingSubFailID := uuid.MustParse("bbbbbbbb-1111-4111-8111-111111111111")
	newURL := "https://example.com/new.xml"
	newID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(newURL))
	newSubFailURL := "https://example.com/new-sub-fail.xml"
	newSubFailID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(newSubFailURL))
	regFailURL := "https://example.com/reg-fail.xml"

	drv := &stubFeedLinkDriver{
		ids: map[string]string{
			"https://example.com/existing.xml":          existingID.String(),
			"https://example.com/existing-sub-fail.xml": existingSubFailID.String(),
		},
		registerErr: map[string]error{
			regFailURL: errors.New("insert feed link failed"),
		},
		subErr: map[uuid.UUID]error{
			existingSubFailID: errors.New("subscribe existing failed"),
			newSubFailID:      errors.New("subscribe new failed"),
		},
	}
	gw := &FeedLinkGateway{db: drv}

	registered, skipped, failed, err := gw.BulkRegister(feedLinkUserCtx(userID), []string{
		newURL,
		"https://example.com/existing.xml",
		newSubFailURL,
		"https://example.com/existing-sub-fail.xml",
		regFailURL,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, registered)
	assert.Equal(t, 1, skipped)
	assert.ElementsMatch(t, []string{newSubFailURL, "https://example.com/existing-sub-fail.xml", regFailURL}, failed)
	assert.ElementsMatch(t, []uuid.UUID{newID, existingID}, drv.subscribed)
	assert.Equal(t, []uuid.UUID{userID, userID}, drv.subUserIDs)
}
