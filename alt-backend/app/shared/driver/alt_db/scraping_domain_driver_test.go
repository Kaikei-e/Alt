package alt_db

import (
	"alt/domain"
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var saveScrapingDomainQueryRe = regexp.MustCompile(`INSERT INTO scraping_domains`)

func TestSaveScrapingDomain_JSONBParam(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ScrapingRepository{pool: mock}

	sd := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AIUse:               domain.AIUseFollowSite,
		RobotsDisallowPaths: []string{"/admin/"},
	}

	// pgxmock's WithArgs checks types: string != []byte.
	// $14 (robots_disallow_paths) must arrive as string, not []byte.
	mock.ExpectQuery(saveScrapingDomainQueryRe.String()).
		WithArgs(
			sd.ID, sd.Domain, sd.Scheme,
			sd.AllowFetchBody, sd.AllowMLTraining, sd.AllowCacheDays,
			sd.ForceRespectRobots, string(domain.AIUseFollowSite), sd.RobotsTxtURL, sd.RobotsTxtContent,
			sd.RobotsTxtFetchedAt, sd.RobotsTxtLastStatus, sd.RobotsCrawlDelaySec,
			string(`["/admin/"]`), pgxmock.AnyArg(), pgxmock.AnyArg(),
		).
		WillReturnRows(pgxmock.NewRows([]string{"ai_use"}).AddRow("follow_site"))

	err = repo.SaveScrapingDomain(context.Background(), sd)
	require.NoError(t, err)
	assert.Equal(t, domain.AIUseFollowSite, sd.AIUse)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveScrapingDomain_EmptyPaths(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ScrapingRepository{pool: mock}

	sd := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "empty.example.com",
		Scheme:              "https",
		RobotsDisallowPaths: []string{},
	}

	mock.ExpectQuery(saveScrapingDomainQueryRe.String()).
		WithArgs(
			sd.ID, sd.Domain, sd.Scheme,
			sd.AllowFetchBody, sd.AllowMLTraining, sd.AllowCacheDays,
			sd.ForceRespectRobots, string(domain.AIUseFollowSite), sd.RobotsTxtURL, sd.RobotsTxtContent,
			sd.RobotsTxtFetchedAt, sd.RobotsTxtLastStatus, sd.RobotsCrawlDelaySec,
			string("[]"), pgxmock.AnyArg(), pgxmock.AnyArg(),
		).
		WillReturnRows(pgxmock.NewRows([]string{"ai_use"}).AddRow("follow_site"))

	err = repo.SaveScrapingDomain(context.Background(), sd)
	require.NoError(t, err)
	assert.Equal(t, domain.AIUseFollowSite, sd.AIUse)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveScrapingDomain_NilPaths(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ScrapingRepository{pool: mock}

	sd := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "nil.example.com",
		Scheme:              "https",
		RobotsDisallowPaths: nil,
	}

	// nil paths should be normalized to "[]" (string), not "null"
	mock.ExpectQuery(saveScrapingDomainQueryRe.String()).
		WithArgs(
			sd.ID, sd.Domain, sd.Scheme,
			sd.AllowFetchBody, sd.AllowMLTraining, sd.AllowCacheDays,
			sd.ForceRespectRobots, string(domain.AIUseFollowSite), sd.RobotsTxtURL, sd.RobotsTxtContent,
			sd.RobotsTxtFetchedAt, sd.RobotsTxtLastStatus, sd.RobotsCrawlDelaySec,
			string("[]"), pgxmock.AnyArg(), pgxmock.AnyArg(),
		).
		WillReturnRows(pgxmock.NewRows([]string{"ai_use"}).AddRow("follow_site"))

	err = repo.SaveScrapingDomain(context.Background(), sd)
	require.NoError(t, err)
	assert.Equal(t, domain.AIUseFollowSite, sd.AIUse)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveScrapingDomain_DBError(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ScrapingRepository{pool: mock}

	sd := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "error.example.com",
		Scheme:              "https",
		RobotsDisallowPaths: []string{},
	}

	mock.ExpectQuery(saveScrapingDomainQueryRe.String()).
		WithArgs(
			sd.ID, sd.Domain, sd.Scheme,
			sd.AllowFetchBody, sd.AllowMLTraining, sd.AllowCacheDays,
			sd.ForceRespectRobots, string(domain.AIUseFollowSite), sd.RobotsTxtURL, sd.RobotsTxtContent,
			sd.RobotsTxtFetchedAt, sd.RobotsTxtLastStatus, sd.RobotsCrawlDelaySec,
			string("[]"), pgxmock.AnyArg(), pgxmock.AnyArg(),
		).
		WillReturnError(errors.New("connection refused"))

	err = repo.SaveScrapingDomain(context.Background(), sd)
	require.Error(t, err)
	require.ErrorContains(t, err, "error saving scraping domain")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveScrapingDomain_ConflictReturnsStoredAIUse(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ScrapingRepository{pool: mock}
	sd := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AIUse:               domain.AIUseFollowSite,
		RobotsDisallowPaths: []string{},
	}

	mock.ExpectQuery(`(?s)INSERT INTO scraping_domains.*ai_use.*ON CONFLICT \(domain\)\s+DO UPDATE SET.*RETURNING ai_use`).
		WithArgs(
			sd.ID, sd.Domain, sd.Scheme,
			sd.AllowFetchBody, sd.AllowMLTraining, sd.AllowCacheDays,
			sd.ForceRespectRobots, string(domain.AIUseFollowSite), sd.RobotsTxtURL, sd.RobotsTxtContent,
			sd.RobotsTxtFetchedAt, sd.RobotsTxtLastStatus, sd.RobotsCrawlDelaySec,
			string("[]"), pgxmock.AnyArg(), pgxmock.AnyArg(),
		).
		WillReturnRows(pgxmock.NewRows([]string{"ai_use"}).AddRow("off"))

	err = repo.SaveScrapingDomain(context.Background(), sd)
	require.NoError(t, err)
	assert.Equal(t, domain.AIUseOff, sd.AIUse)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetAndListScrapingDomain_ReadAIUse(t *testing.T) {
	cols := []string{
		"id", "domain", "scheme", "allow_fetch_body", "allow_ml_training",
		"allow_cache_days", "force_respect_robots", "ai_use", "robots_txt_url", "robots_txt_content",
		"robots_txt_fetched_at", "robots_txt_last_status", "robots_crawl_delay_sec",
		"robots_disallow_paths", "created_at", "updated_at",
	}
	id := uuid.New()
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)

	t.Run("GetScrapingDomainByDomain", func(t *testing.T) {
		mock, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer mock.Close()

		mock.ExpectQuery(`(?s)SELECT .*ai_use.* FROM scraping_domains\s+WHERE domain = \$1`).
			WithArgs("example.com").
			WillReturnRows(pgxmock.NewRows(cols).AddRow(
				id, "example.com", "https", true, true, 7, true, "on_request",
				nil, nil, nil, nil, nil, []byte("[]"), now, now,
			))

		sd, err := (&ScrapingRepository{pool: mock}).GetScrapingDomainByDomain(context.Background(), "example.com")
		require.NoError(t, err)
		require.NotNil(t, sd)
		assert.Equal(t, domain.AIUseOnRequest, sd.AIUse)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("GetScrapingDomainByID", func(t *testing.T) {
		mock, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer mock.Close()

		mock.ExpectQuery(`(?s)SELECT .*ai_use.* FROM scraping_domains\s+WHERE id = \$1`).
			WithArgs(id).
			WillReturnRows(pgxmock.NewRows(cols).AddRow(
				id, "example.com", "https", true, true, 7, true, "off",
				nil, nil, nil, nil, nil, []byte("[]"), now, now,
			))

		sd, err := (&ScrapingRepository{pool: mock}).GetScrapingDomainByID(context.Background(), id)
		require.NoError(t, err)
		require.NotNil(t, sd)
		assert.Equal(t, domain.AIUseOff, sd.AIUse)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ListScrapingDomains", func(t *testing.T) {
		mock, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer mock.Close()

		mock.ExpectQuery(`(?s)SELECT .*ai_use.* FROM scraping_domains\s+ORDER BY`).
			WithArgs(50, 0).
			WillReturnRows(pgxmock.NewRows(cols).AddRow(
				id, "example.com", "https", true, true, 7, true, "on_request",
				nil, nil, nil, nil, nil, []byte("[]"), now, now,
			))

		list, err := (&ScrapingRepository{pool: mock}).ListScrapingDomains(context.Background(), 0, 50)
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, domain.AIUseOnRequest, list[0].AIUse)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestUpdateScrapingDomainPolicy_AIUse(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	id := uuid.New()
	aiUse := domain.AIUseOff
	aiUseStr := string(aiUse)
	mock.ExpectExec(`(?s)UPDATE scraping_domains.*ai_use = COALESCE\(\$6, ai_use\)`).
		WithArgs(id, (*bool)(nil), (*bool)(nil), (*int)(nil), (*bool)(nil), &aiUseStr).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))

	err = (&ScrapingRepository{pool: mock}).UpdateScrapingDomainPolicy(context.Background(), id, &domain.ScrapingPolicyUpdate{AIUse: &aiUse})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
