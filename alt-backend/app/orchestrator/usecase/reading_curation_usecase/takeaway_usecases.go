package reading_curation_usecase

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"alt/domain"
	"alt/orchestrator/port/article_url_lookup_port"
	"alt/orchestrator/port/reading_connections_read_port"
	"alt/orchestrator/port/reading_curation_port"
	"alt/shared/port/knowledge_event_port"
)

const (
	revisitFetchCap       int32 = 500
	revisitRecentReadsCap int32 = 50
	revisitRecentWindow         = 48 * time.Hour

	defaultTakeawayPageSize int32 = 30
	maxTakeawayPageSize     int32 = 50

	enrichConcurrency = 4

	maxUTCOffsetMinutes int32 = 840
)

// TakeawayView is a takeaway plus the article context the UI needs to render it.
type TakeawayView struct {
	Annotation   domain.ArticleAnnotation
	ArticleTitle string
	ArticleURL   string
	ThemeIDs     []string
}

// enricher adds article title/url and theme ids to takeaways.
type enricher struct {
	articles article_url_lookup_port.ArticleURLLookupPort
	themes   reading_curation_port.ListThemeIDsForArticlesPort
}

// sources looks up title/url for the given articles with bounded concurrency.
// A failed or empty lookup yields a blank title/url (the row still renders)
// and a warning; enrichment is presentation, not part of the selection.
func (e enricher) sources(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID) map[uuid.UUID]domain.ArticleSource {
	out := make(map[uuid.UUID]domain.ArticleSource, len(articleIDs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, enrichConcurrency)
	for _, id := range articleIDs {
		wg.Add(1)
		sem <- struct{}{}
		go func(id uuid.UUID) {
			defer wg.Done()
			defer func() { <-sem }()
			src, err := e.articles.LookupArticleSource(ctx, id.String(), userID)
			if err != nil {
				slog.WarnContext(ctx, "takeaway_article_source_lookup_failed", "article_id", id.String(), "error", err)
				return
			}
			mu.Lock()
			out[id] = src
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return out
}

func uniqueArticleIDs(anns []domain.ArticleAnnotation) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(anns))
	out := make([]uuid.UUID, 0, len(anns))
	for _, a := range anns {
		if !seen[a.ArticleID] {
			seen[a.ArticleID] = true
			out = append(out, a.ArticleID)
		}
	}
	return out
}

func (e enricher) views(ctx context.Context, userID uuid.UUID, anns []domain.ArticleAnnotation) ([]TakeawayView, error) {
	if len(anns) == 0 {
		return nil, nil
	}
	ids := uniqueArticleIDs(anns)
	themes, err := e.themes.ListThemeIDsForArticles(ctx, userID, ids)
	if err != nil {
		return nil, fmt.Errorf("list theme ids for takeaways: %w", err)
	}
	srcs := e.sources(ctx, userID, ids)
	out := make([]TakeawayView, 0, len(anns))
	for _, a := range anns {
		out = append(out, TakeawayView{
			Annotation:   a,
			ArticleTitle: srcs[a.ArticleID].Title,
			ArticleURL:   srcs[a.ArticleID].URL,
			ThemeIDs:     themes[a.ArticleID],
		})
	}
	return out, nil
}

// RevisitLaneConfig carries the ADR-001049 evaluation gate into the selector's
// related-read lane. Enabled=false turns the lane off entirely.
type RevisitLaneConfig struct {
	Enabled          bool
	ThresholdVersion int
}

type RevisitDeps struct {
	Takeaways   reading_curation_port.ListTakeawaysPort
	Themes      reading_curation_port.ListThemeIDsForArticlesPort
	Articles    article_url_lookup_port.ArticleURLLookupPort
	Connections reading_connections_read_port.ListReadingConnectionsPort
	Reads       reading_connections_read_port.ListRecentReadsPort
	Now         func() time.Time
	Lane        RevisitLaneConfig
}

type RevisitItem struct {
	Takeaway            TakeawayView
	Reason              RevisitReason
	DaysSinceSaved      int
	RelatedArticleID    uuid.UUID
	RelatedArticleTitle string
}

type RevisitResult struct {
	Items            []RevisitItem
	SelectorVersion  int32
	TotalCount       int
	TotalCountCapped bool
}

type ListRevisitTakeawaysUsecase struct {
	deps RevisitDeps
}

// NewListRevisitTakeawaysUsecase panics on any missing dependency. The
// connection ports are required exactly when the lane is enabled (Rule 8).
func NewListRevisitTakeawaysUsecase(deps RevisitDeps) *ListRevisitTakeawaysUsecase {
	if deps.Takeaways == nil || deps.Themes == nil || deps.Articles == nil {
		panic("reading_curation_usecase: ListRevisitTakeaways requires takeaway, theme and article ports")
	}
	if deps.Now == nil {
		panic("reading_curation_usecase: now clock is required")
	}
	if deps.Lane.Enabled {
		if deps.Connections == nil || deps.Reads == nil {
			panic("reading_curation_usecase: related-read lane enabled without connection and recent-read ports")
		}
		if deps.Lane.ThresholdVersion <= 0 {
			panic("reading_curation_usecase: related-read lane enabled without a threshold version")
		}
	}
	return &ListRevisitTakeawaysUsecase{deps: deps}
}

// Execute selects today's revisit rows. utcOffsetMinutes is the client's fixed
// offset from UTC (-840..840); it buckets created_at into the client's days.
func (u *ListRevisitTakeawaysUsecase) Execute(ctx context.Context, userID uuid.UUID, rawLocalDate string, utcOffsetMinutes int32) (*RevisitResult, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("%w: user_id is required", domain.ErrInvalidAnnotationInput)
	}
	if utcOffsetMinutes < -maxUTCOffsetMinutes || utcOffsetMinutes > maxUTCOffsetMinutes {
		return nil, fmt.Errorf("%w: utc_offset_minutes must be within -%d..%d", domain.ErrInvalidAnnotationInput, maxUTCOffsetMinutes, maxUTCOffsetMinutes)
	}
	localDate, err := time.Parse("2006-01-02", rawLocalDate)
	if err != nil {
		return nil, fmt.Errorf("%w: local_date must be YYYY-MM-DD", domain.ErrInvalidAnnotationInput)
	}
	now := u.deps.Now().UTC()
	clientNow := now.Add(time.Duration(utcOffsetMinutes) * time.Minute)
	today := time.Date(clientNow.Year(), clientNow.Month(), clientNow.Day(), 0, 0, 0, 0, time.UTC)
	if diff := localDate.Sub(today); diff > 24*time.Hour || diff < -24*time.Hour {
		return nil, fmt.Errorf("%w: local_date is more than one day from the client date", domain.ErrInvalidAnnotationInput)
	}

	rows, err := u.deps.Takeaways.ListTakeaways(ctx, userID, reading_curation_port.TakeawayQuery{Limit: revisitFetchCap})
	if err != nil {
		return nil, fmt.Errorf("list takeaways for revisit: %w", err)
	}
	byAnnotation := make(map[uuid.UUID]domain.ArticleAnnotation, len(rows))
	cands := make([]RevisitCandidate, 0, len(rows))
	for _, r := range rows {
		byAnnotation[r.AnnotationID] = r
		cands = append(cands, candidateFromAnnotation(r))
	}

	in := RevisitInput{LocalDate: localDate, UTCOffsetMinutes: int(utcOffsetMinutes), Candidates: cands}
	if u.deps.Lane.Enabled {
		in.Related, err = u.relatedCandidates(ctx, userID, now, cands)
		if err != nil {
			return nil, err
		}
	}
	selected := SelectRevisit(in)

	anns := make([]domain.ArticleAnnotation, 0, len(selected))
	for _, s := range selected {
		anns = append(anns, byAnnotation[s.AnnotationID])
	}
	enr := enricher{articles: u.deps.Articles, themes: u.deps.Themes}
	views, err := enr.views(ctx, userID, anns)
	if err != nil {
		return nil, err
	}

	relatedTitles := map[uuid.UUID]string{}
	var relatedIDs []uuid.UUID
	for _, s := range selected {
		if s.Reason == ReasonRelatedRecentRead {
			relatedIDs = append(relatedIDs, s.RelatedArticleID)
		}
	}
	for id, src := range enr.sources(ctx, userID, relatedIDs) {
		relatedTitles[id] = src.Title
	}

	items := make([]RevisitItem, 0, len(selected))
	for i, s := range selected {
		items = append(items, RevisitItem{
			Takeaway:            views[i],
			Reason:              s.Reason,
			DaysSinceSaved:      s.DaysSinceSaved,
			RelatedArticleID:    s.RelatedArticleID,
			RelatedArticleTitle: relatedTitles[s.RelatedArticleID],
		})
	}
	return &RevisitResult{
		Items:            items,
		SelectorVersion:  RevisitSelectorVersion,
		TotalCount:       len(rows),
		TotalCountCapped: len(rows) >= int(revisitFetchCap),
	}, nil
}

func candidateFromAnnotation(a domain.ArticleAnnotation) RevisitCandidate {
	return RevisitCandidate{
		AnnotationID: a.AnnotationID,
		ArticleID:    a.ArticleID,
		Stance:       a.Stance,
		CreatedAt:    a.CreatedAt,
		HiddenAt:     a.HiddenAt,
		ResolvedAt:   a.ResolvedAt,
	}
}

// relatedCandidates finds takeaways on articles connected to what the user read
// in the last 48 hours. Origins are walked newest read first and their
// connections in rank order, skipping those judged not_connected. Only the
// newest non-hidden takeaway per target, from the fetched 500, is considered.
func (u *ListRevisitTakeawaysUsecase) relatedCandidates(ctx context.Context, userID uuid.UUID, now time.Time, cands []RevisitCandidate) ([]RelatedRecentCandidate, error) {
	reads, err := u.deps.Reads.ListRecentReads(ctx, userID, now.Add(-revisitRecentWindow), now, revisitRecentReadsCap)
	if err != nil {
		return nil, fmt.Errorf("list recent reads for revisit: %w", err)
	}
	if len(reads) == 0 {
		return nil, nil
	}
	origins := make([]uuid.UUID, 0, len(reads))
	for _, r := range reads {
		origins = append(origins, r.ArticleID)
	}
	snap, err := u.deps.Connections.ListReadingConnections(ctx, userID, origins, u.deps.Lane.ThresholdVersion)
	if err != nil {
		return nil, fmt.Errorf("list reading connections for revisit: %w", err)
	}

	newestVisible := map[uuid.UUID]RevisitCandidate{}
	for _, c := range cands { // cands arrive created_at DESC
		if c.HiddenAt != nil {
			continue
		}
		if _, ok := newestVisible[c.ArticleID]; !ok {
			newestVisible[c.ArticleID] = c
		}
	}

	byOrigin := map[uuid.UUID][]domain.ReadingConnection{}
	for _, c := range snap.Connections {
		byOrigin[c.OriginArticleID] = append(byOrigin[c.OriginArticleID], c)
	}
	var out []RelatedRecentCandidate
	for _, origin := range origins {
		conns := byOrigin[origin]
		sortByRank(conns)
		for _, c := range conns {
			if c.Judgment == domain.ConnectionJudgmentNotConnected || c.TargetArticleID == origin {
				continue
			}
			tk, ok := newestVisible[c.TargetArticleID]
			if !ok {
				continue
			}
			out = append(out, RelatedRecentCandidate{Takeaway: tk, OriginArticleID: origin})
		}
	}
	return out, nil
}

func sortByRank(cs []domain.ReadingConnection) {
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0 && cs[j].Rank < cs[j-1].Rank; j-- {
			cs[j], cs[j-1] = cs[j-1], cs[j]
		}
	}
}

// --- ListTakeaways -------------------------------------------------------

type TakeawayPage struct {
	Items         []TakeawayView
	NextPageToken string
}

type ListTakeawaysUsecase struct {
	takeaways reading_curation_port.ListTakeawaysPort
	enr       enricher
}

func NewListTakeawaysUsecase(
	takeaways reading_curation_port.ListTakeawaysPort,
	themes reading_curation_port.ListThemeIDsForArticlesPort,
	articles article_url_lookup_port.ArticleURLLookupPort,
) *ListTakeawaysUsecase {
	if takeaways == nil || themes == nil || articles == nil {
		panic("reading_curation_usecase: ListTakeaways requires takeaway, theme and article ports")
	}
	return &ListTakeawaysUsecase{takeaways: takeaways, enr: enricher{articles: articles, themes: themes}}
}

type takeawayPageToken struct {
	CreatedAt    string `json:"c"`
	AnnotationID string `json:"a"`
}

func encodePageToken(a domain.ArticleAnnotation) string {
	raw, _ := json.Marshal(takeawayPageToken{CreatedAt: a.CreatedAt.UTC().Format(time.RFC3339Nano), AnnotationID: a.AnnotationID.String()})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePageToken(tok string) (time.Time, uuid.UUID, error) {
	bad := fmt.Errorf("%w: invalid page_token", domain.ErrInvalidAnnotationInput)
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return time.Time{}, uuid.Nil, bad
	}
	var t takeawayPageToken
	if err := json.Unmarshal(raw, &t); err != nil {
		return time.Time{}, uuid.Nil, bad
	}
	created, err := time.Parse(time.RFC3339Nano, t.CreatedAt)
	if err != nil {
		return time.Time{}, uuid.Nil, bad
	}
	id, err := uuid.Parse(t.AnnotationID)
	if err != nil {
		return time.Time{}, uuid.Nil, bad
	}
	return created, id, nil
}

func (u *ListTakeawaysUsecase) Execute(ctx context.Context, userID uuid.UUID, pageSize int32, pageToken string) (*TakeawayPage, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("%w: user_id is required", domain.ErrInvalidAnnotationInput)
	}
	if pageSize <= 0 {
		pageSize = defaultTakeawayPageSize
	} else if pageSize > maxTakeawayPageSize {
		pageSize = maxTakeawayPageSize
	}
	q := reading_curation_port.TakeawayQuery{Limit: pageSize + 1}
	if pageToken != "" {
		created, id, err := decodePageToken(pageToken)
		if err != nil {
			return nil, err
		}
		q.CursorCreatedAt = &created
		q.CursorAnnotationID = id
	}
	rows, err := u.takeaways.ListTakeaways(ctx, userID, q)
	if err != nil {
		return nil, fmt.Errorf("list takeaways: %w", err)
	}
	next := ""
	if len(rows) > int(pageSize) {
		rows = rows[:pageSize]
		next = encodePageToken(rows[len(rows)-1])
	}
	views, err := u.enr.views(ctx, userID, rows)
	if err != nil {
		return nil, err
	}
	return &TakeawayPage{Items: views, NextPageToken: next}, nil
}

// --- Hide / Resolve ------------------------------------------------------

type annotationHiddenPayload struct {
	AnnotationID string `json:"annotation_id"`
	HiddenAt     string `json:"hidden_at"`
}

type annotationResolvedPayload struct {
	AnnotationID   string `json:"annotation_id"`
	ResolvedAt     string `json:"resolved_at"`
	ResolutionNote string `json:"resolution_note"`
}

// ownedAnnotation loads the caller's own annotation; absent, deleted or
// foreign ids all surface as ErrTakeawayNotFound so ownership is not leaked.
func ownedAnnotation(ctx context.Context, lookup reading_curation_port.GetAnnotationsByIDsPort, userID, annotationID uuid.UUID) (domain.ArticleAnnotation, error) {
	found, err := lookup.GetAnnotationsByIDs(ctx, userID, []uuid.UUID{annotationID})
	if err != nil {
		return domain.ArticleAnnotation{}, fmt.Errorf("look up annotation: %w", err)
	}
	for _, a := range found {
		if a.AnnotationID == annotationID {
			return a, nil
		}
	}
	return domain.ArticleAnnotation{}, domain.ErrTakeawayNotFound
}

type HideTakeawayUsecase struct {
	appendPort knowledge_event_port.AppendKnowledgeEventPort
	lookup     reading_curation_port.GetAnnotationsByIDsPort
	now        func() time.Time
}

func NewHideTakeawayUsecase(
	appendPort knowledge_event_port.AppendKnowledgeEventPort,
	lookup reading_curation_port.GetAnnotationsByIDsPort,
	now func() time.Time,
) *HideTakeawayUsecase {
	if appendPort == nil || lookup == nil {
		panic("reading_curation_usecase: HideTakeaway requires append and lookup ports")
	}
	if now == nil {
		panic("reading_curation_usecase: now clock is required")
	}
	return &HideTakeawayUsecase{appendPort: appendPort, lookup: lookup, now: now}
}

func (u *HideTakeawayUsecase) Execute(ctx context.Context, userID, tenantID uuid.UUID, rawAnnotationID, rawClientEventID string) error {
	if userID == uuid.Nil {
		return fmt.Errorf("%w: user_id is required", domain.ErrInvalidAnnotationInput)
	}
	annotationID, err := uuid.Parse(rawAnnotationID)
	if err != nil {
		return fmt.Errorf("%w: invalid annotation_id", domain.ErrInvalidAnnotationInput)
	}
	if _, err := uuid.Parse(rawClientEventID); err != nil {
		return fmt.Errorf("%w: invalid client_event_id", domain.ErrInvalidAnnotationInput)
	}
	if _, err := ownedAnnotation(ctx, u.lookup, userID, annotationID); err != nil {
		return err
	}

	at := u.now().UTC()
	payload, err := json.Marshal(annotationHiddenPayload{AnnotationID: annotationID.String(), HiddenAt: at.Format(time.RFC3339Nano)})
	if err != nil {
		return fmt.Errorf("marshal reading.annotation_hidden.v1: %w", err)
	}
	uid := userID
	ke := domain.KnowledgeEvent{
		EventID:       uuid.New(),
		OccurredAt:    at,
		TenantID:      tenantID,
		UserID:        &uid,
		ActorType:     domain.ActorUser,
		ActorID:       userID.String(),
		EventType:     domain.EventReadingAnnotationHidden,
		AggregateType: domain.AggregateReadingAnnotation,
		AggregateID:   annotationID.String(),
		DedupeKey:     "reading.annotation_hidden:" + annotationID.String(),
		Payload:       payload,
	}
	if _, err := u.appendPort.AppendKnowledgeEvent(ctx, ke); err != nil {
		return fmt.Errorf("hide takeaway from revisit: %w", err)
	}
	return nil
}

type ResolveTakeawayQuestionUsecase struct {
	appendPort knowledge_event_port.AppendKnowledgeEventPort
	lookup     reading_curation_port.GetAnnotationsByIDsPort
	now        func() time.Time
}

func NewResolveTakeawayQuestionUsecase(
	appendPort knowledge_event_port.AppendKnowledgeEventPort,
	lookup reading_curation_port.GetAnnotationsByIDsPort,
	now func() time.Time,
) *ResolveTakeawayQuestionUsecase {
	if appendPort == nil || lookup == nil {
		panic("reading_curation_usecase: ResolveTakeawayQuestion requires append and lookup ports")
	}
	if now == nil {
		panic("reading_curation_usecase: now clock is required")
	}
	return &ResolveTakeawayQuestionUsecase{appendPort: appendPort, lookup: lookup, now: now}
}

func (u *ResolveTakeawayQuestionUsecase) Execute(ctx context.Context, userID, tenantID uuid.UUID, rawAnnotationID, rawNote, rawClientEventID string) error {
	if userID == uuid.Nil {
		return fmt.Errorf("%w: user_id is required", domain.ErrInvalidAnnotationInput)
	}
	annotationID, err := uuid.Parse(rawAnnotationID)
	if err != nil {
		return fmt.Errorf("%w: invalid annotation_id", domain.ErrInvalidAnnotationInput)
	}
	if _, err := uuid.Parse(rawClientEventID); err != nil {
		return fmt.Errorf("%w: invalid client_event_id", domain.ErrInvalidAnnotationInput)
	}
	note, ok := domain.SanitizeMicroText(rawNote)
	if !ok {
		return fmt.Errorf("%w: resolution_note exceeds %d characters", domain.ErrInvalidAnnotationInput, domain.MaxCurationTextRunes)
	}
	ann, err := ownedAnnotation(ctx, u.lookup, userID, annotationID)
	if err != nil {
		return err
	}
	if ann.Stance != domain.StanceQuestion {
		return fmt.Errorf("%w: only a question takeaway can be resolved", domain.ErrInvalidAnnotationInput)
	}

	at := u.now().UTC()
	payload, err := json.Marshal(annotationResolvedPayload{
		AnnotationID:   annotationID.String(),
		ResolvedAt:     at.Format(time.RFC3339Nano),
		ResolutionNote: note,
	})
	if err != nil {
		return fmt.Errorf("marshal reading.annotation_resolved.v1: %w", err)
	}
	uid := userID
	ke := domain.KnowledgeEvent{
		EventID:       uuid.New(),
		OccurredAt:    at,
		TenantID:      tenantID,
		UserID:        &uid,
		ActorType:     domain.ActorUser,
		ActorID:       userID.String(),
		EventType:     domain.EventReadingAnnotationResolved,
		AggregateType: domain.AggregateReadingAnnotation,
		AggregateID:   annotationID.String(),
		DedupeKey:     "reading.annotation_resolved:" + annotationID.String(),
		Payload:       payload,
	}
	if _, err := u.appendPort.AppendKnowledgeEvent(ctx, ke); err != nil {
		return fmt.Errorf("resolve takeaway question: %w", err)
	}
	return nil
}
