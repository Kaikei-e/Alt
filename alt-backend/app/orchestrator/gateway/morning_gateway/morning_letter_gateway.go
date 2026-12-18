package morning_gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"alt/domain"
	"alt/orchestrator/port/morning_letter_port"
	"alt/utils/logger"

	"github.com/google/uuid"
)

// bytesReader wraps a byte slice in an io.Reader for http request bodies.
func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

// MorningLetterGateway implements MorningLetterRepository by calling recap-worker REST.
type MorningLetterGateway struct {
	articles       articleBatchReader
	httpClient     *http.Client
	recapWorkerURL string
}

// NewMorningLetterGatewayWithConfig creates a MorningLetterGateway using the
// injected HTTP client and recap-worker base URL. It panics on missing
// dependencies — see NewMorningGatewayWithConfig.
func NewMorningLetterGatewayWithConfig(articles articleBatchReader, httpClient *http.Client, recapWorkerURL string) morning_letter_port.MorningLetterRepository {
	if articles == nil {
		panic("morning_gateway: an article batch reader is required — articles moved to alt-data-hub in ADR-000954 Wave 3")
	}
	if httpClient == nil {
		panic("morning_gateway: an HTTP client is required")
	}
	if recapWorkerURL == "" {
		panic("morning_gateway: recap-worker URL is required")
	}
	return &MorningLetterGateway{
		articles:       articles,
		httpClient:     httpClient,
		recapWorkerURL: recapWorkerURL,
	}
}

// --- REST response DTOs ---

type MorningLetterAPIResponse struct {
	ID                 string                     `json:"id"`
	TargetDate         string                     `json:"target_date"`
	EditionTimezone    string                     `json:"edition_timezone"`
	IsDegraded         bool                       `json:"is_degraded"`
	SchemaVersion      int                        `json:"schema_version"`
	GenerationRevision int                        `json:"generation_revision"`
	Model              *string                    `json:"model"`
	CreatedAt          string                     `json:"created_at"`
	Etag               string                     `json:"etag"`
	Body               MorningLetterBodyAPI       `json:"body"`
	SurfaceStatus      *domain.RecapSurfaceStatus `json:"surface_status"`
}

type MorningLetterBodyAPI struct {
	Lead                  string                    `json:"lead"`
	Sections              []MorningLetterSectionAPI `json:"sections"`
	GeneratedAt           string                    `json:"generated_at"`
	SourceRecapWindowDays *int                      `json:"source_recap_window_days,omitempty"`
	ThroughLine           string                    `json:"through_line,omitempty"`
	PreviousLetterRef     *PreviousLetterRefAPI     `json:"previous_letter_ref,omitempty"`
}

type PreviousLetterRefAPI struct {
	ID          string `json:"id"`
	TargetDate  string `json:"target_date"`
	ThroughLine string `json:"through_line"`
}

type MorningLetterSectionAPI struct {
	Key        string         `json:"key"`
	Title      string         `json:"title"`
	Bullets    []string       `json:"bullets"`
	Genre      *string        `json:"genre,omitempty"`
	Narrative  string         `json:"narrative,omitempty"`
	WhyReasons []WhyReasonAPI `json:"why_reasons,omitempty"`
}

type WhyReasonAPI struct {
	Code  string `json:"code"`
	RefID string `json:"ref_id,omitempty"`
	Tag   string `json:"tag,omitempty"`
}

type RegenerateLatestRequestAPI struct {
	EditionTimezone string `json:"edition_timezone,omitempty"`
}

type MorningLetterSourceAPI struct {
	LetterID   string `json:"letter_id"`
	SectionKey string `json:"section_key"`
	ArticleID  string `json:"article_id"`
	SourceType string `json:"source_type"`
	Position   int    `json:"position"`
}

func (g *MorningLetterGateway) GetLatestLetter(ctx context.Context) (*domain.MorningLetterDocument, error) {
	return g.fetchLetter(ctx, fmt.Sprintf("%s/v1/morning/letters/latest", g.recapWorkerURL))
}

func (g *MorningLetterGateway) GetLetterByDate(ctx context.Context, targetDate string) (*domain.MorningLetterDocument, error) {
	parsed, err := time.Parse("2006-01-02", targetDate)
	if err != nil || parsed.Format("2006-01-02") != targetDate {
		return nil, fmt.Errorf("invalid target_date %q: expected YYYY-MM-DD", targetDate)
	}
	return g.fetchLetter(ctx, fmt.Sprintf("%s/v1/morning/letters/%s", g.recapWorkerURL, url.PathEscape(targetDate)))
}

func (g *MorningLetterGateway) fetchLetter(ctx context.Context, url string) (*domain.MorningLetterDocument, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch morning letter: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("recap-worker returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var apiResp MorningLetterAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("failed to decode morning letter response: %w", err)
	}

	return mapAPIToDomain(&apiResp)
}

func (g *MorningLetterGateway) GetLetterSources(ctx context.Context, letterID string) ([]*domain.MorningLetterSourceEntry, error) {
	parsed, err := uuid.Parse(letterID)
	if err != nil || parsed.String() != letterID {
		return nil, fmt.Errorf("invalid letter_id %q: must be a canonical UUID", letterID)
	}
	reqURL := fmt.Sprintf("%s/v1/morning/letters/%s/sources", g.recapWorkerURL, url.PathEscape(parsed.String()))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch letter sources: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("recap-worker returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var apiSources []MorningLetterSourceAPI
	if err := json.NewDecoder(resp.Body).Decode(&apiSources); err != nil {
		return nil, fmt.Errorf("failed to decode letter sources: %w", err)
	}

	if len(apiSources) == 0 {
		return []*domain.MorningLetterSourceEntry{}, nil
	}

	// Collect article IDs to fetch feed_id from DB
	articleIDs := extractSourceArticleIDs(apiSources)

	// Fetch articles to get feed_id mapping
	feedIDMap := make(map[uuid.UUID]uuid.UUID)
	if len(articleIDs) > 0 {
		articles, err := g.articles.FetchArticlesByIDs(ctx, articleIDs)
		if err != nil {
			logger.Logger.WarnContext(ctx, "Failed to fetch articles for feed_id mapping", "error", err)
		} else {
			for _, a := range articles {
				feedIDMap[a.ID] = a.FeedID
			}
		}
	}

	// Map to domain, dropping sources with unknown articles
	result, dropped := mapSourcesToDomain(apiSources, feedIDMap)
	for _, s := range dropped {
		logger.Logger.WarnContext(ctx, "Article not found for morning letter source, dropping",
			"article_id", s.ArticleID, "letter_id", s.LetterID, "section_key", s.SectionKey)
	}

	return result, nil
}

func mapAPIToDomain(api *MorningLetterAPIResponse) (*domain.MorningLetterDocument, error) {
	sections := make([]domain.MorningLetterSection, len(api.Body.Sections))
	for i, s := range api.Body.Sections {
		genre := ""
		if s.Genre != nil {
			genre = *s.Genre
		}
		whys := make([]domain.WhyReason, len(s.WhyReasons))
		for j, w := range s.WhyReasons {
			whys[j] = domain.WhyReason{Code: w.Code, RefID: w.RefID, Tag: w.Tag}
		}
		sections[i] = domain.MorningLetterSection{
			Key:        s.Key,
			Title:      s.Title,
			Bullets:    s.Bullets,
			Genre:      genre,
			Narrative:  s.Narrative,
			WhyReasons: whys,
		}
	}

	model := ""
	if api.Model != nil {
		model = *api.Model
	}

	generatedAt, err := time.Parse(time.RFC3339, api.Body.GeneratedAt)
	if err != nil {
		return nil, fmt.Errorf("invalid morning letter generated_at: %w", err)
	}
	createdAt, err := time.Parse(time.RFC3339, api.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("invalid morning letter created_at: %w", err)
	}

	var prev *domain.PreviousLetterRef
	if p := api.Body.PreviousLetterRef; p != nil {
		prev = &domain.PreviousLetterRef{
			ID:          p.ID,
			TargetDate:  p.TargetDate,
			ThroughLine: p.ThroughLine,
		}
	}

	return &domain.MorningLetterDocument{
		ID:                 api.ID,
		TargetDate:         api.TargetDate,
		EditionTimezone:    api.EditionTimezone,
		IsDegraded:         api.IsDegraded,
		SchemaVersion:      api.SchemaVersion,
		GenerationRevision: api.GenerationRevision,
		Model:              model,
		CreatedAt:          createdAt,
		Etag:               api.Etag,
		Body: domain.MorningLetterBody{
			Lead:                  api.Body.Lead,
			Sections:              sections,
			GeneratedAt:           generatedAt,
			SourceRecapWindowDays: api.Body.SourceRecapWindowDays,
			ThroughLine:           api.Body.ThroughLine,
			PreviousLetterRef:     prev,
		},
		SurfaceStatus: api.SurfaceStatus,
	}, nil
}

// RegenerateLatest POSTs to recap-worker to trigger on-demand projection.
func (g *MorningLetterGateway) RegenerateLatest(ctx context.Context, editionTimezone string) (*domain.MorningLetterDocument, error) {
	url := fmt.Sprintf("%s/v1/morning/letters/regenerate", g.recapWorkerURL)
	bodyBytes, err := buildRegeneratePayload(editionTimezone)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal regenerate payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytesReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create regenerate request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call recap-worker regenerate: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusConflict {
		return nil, domain.ErrMorningRegenerationInFlight
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("recap-worker regenerate returned %d: %s", resp.StatusCode, string(b))
	}

	var apiResp MorningLetterAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("failed to decode regenerate response: %w", err)
	}
	return mapAPIToDomain(&apiResp)
}

func extractSourceArticleIDs(apiSources []MorningLetterSourceAPI) []uuid.UUID {
	articleIDs := make([]uuid.UUID, 0, len(apiSources))
	for _, s := range apiSources {
		if id, err := uuid.Parse(s.ArticleID); err == nil {
			articleIDs = append(articleIDs, id)
		}
	}
	return articleIDs
}

func mapSourcesToDomain(apiSources []MorningLetterSourceAPI, feedIDMap map[uuid.UUID]uuid.UUID) ([]*domain.MorningLetterSourceEntry, []MorningLetterSourceAPI) {
	result := make([]*domain.MorningLetterSourceEntry, 0, len(apiSources))
	var dropped []MorningLetterSourceAPI
	for _, s := range apiSources {
		articleID, err := uuid.Parse(s.ArticleID)
		if err != nil {
			continue
		}
		feedID, ok := feedIDMap[articleID]
		if !ok {
			dropped = append(dropped, s)
			continue
		}
		result = append(result, &domain.MorningLetterSourceEntry{
			LetterID:   s.LetterID,
			SectionKey: s.SectionKey,
			ArticleID:  articleID,
			SourceType: s.SourceType,
			Position:   s.Position,
			FeedID:     feedID,
		})
	}
	return result, dropped
}

func buildRegeneratePayload(editionTimezone string) ([]byte, error) {
	payload := RegenerateLatestRequestAPI{EditionTimezone: editionTimezone}
	return json.Marshal(payload)
}
