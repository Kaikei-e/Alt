package reading_curation_usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"alt/domain"
	"alt/orchestrator/port/article_url_lookup_port"
	"alt/orchestrator/port/reading_connection_port"
	"alt/orchestrator/port/reading_connections_read_port"
	"alt/orchestrator/port/reading_curation_port"
	"alt/shared/port/knowledge_event_port"
)

const (
	maxConnectionsPerArticle = 3
	maxTakeawaysPerTarget    = 2
	// connectionTakeawayFetchCap bounds the takeaway rows fetched for the
	// (at most 3) targets; hidden ones are filtered out afterwards.
	connectionTakeawayFetchCap int32 = 200
)

// ConnectionsGate is the ADR-001049 evaluation gate as the usecases see it.
// Enabled=false means every other field is ignored.
type ConnectionsGate struct {
	Enabled          bool
	Representation   string
	MinSimilarity    float64
	ThresholdVersion int
}

// ConnectionsDeps are the ports of the article-connection usecases. When the
// gate is disabled only Now is required; when enabled every port is.
type ConnectionsDeps struct {
	Gate        ConnectionsGate
	Reads       reading_connections_read_port.ListRecentReadsPort
	Connections reading_connections_read_port.ListReadingConnectionsPort
	Similarity  reading_connection_port.CandidateSimilarityPort
	Append      knowledge_event_port.AppendKnowledgeEventPort
	Takeaways   reading_curation_port.ListTakeawaysPort
	Articles    article_url_lookup_port.ArticleURLLookupPort
	Now         func() time.Time
}

func (d ConnectionsDeps) validate(name string) {
	if d.Now == nil {
		panic("reading_curation_usecase: " + name + " requires a clock")
	}
	if !d.Gate.Enabled {
		return
	}
	if d.Reads == nil || d.Connections == nil || d.Similarity == nil || d.Append == nil || d.Takeaways == nil || d.Articles == nil {
		panic("reading_curation_usecase: " + name + " enabled without all of reads, connections, similarity, append, takeaway and article ports")
	}
	if d.Gate.Representation == "" || d.Gate.MinSimilarity <= 0 || d.Gate.ThresholdVersion <= 0 {
		panic("reading_curation_usecase: " + name + " enabled without representation, min similarity and threshold version")
	}
}

// ArticleConnectionView is one connected article with the context the reader
// shows: title, when it was read, and the caller's own takeaways on it.
type ArticleConnectionView struct {
	TargetArticleID uuid.UUID
	Title           string
	URL             string
	ReadAt          *time.Time
	Takeaways       []domain.ArticleAnnotation
	Judgment        string
}

type connectionProposedPayload struct {
	OriginArticleID  string  `json:"origin_article_id"`
	TargetArticleID  string  `json:"target_article_id"`
	ThresholdVersion int     `json:"threshold_version"`
	Similarity       float64 `json:"similarity"`
	Representation   string  `json:"representation"`
	Rank             int     `json:"rank"`
	ProposedAt       string  `json:"proposed_at"`
}

type connectionsEvaluatedPayload struct {
	OriginArticleID  string  `json:"origin_article_id"`
	ThresholdVersion int     `json:"threshold_version"`
	Representation   string  `json:"representation"`
	MinSimilarity    float64 `json:"min_similarity"`
	CandidateCount   int     `json:"candidate_count"`
	Truncated        bool    `json:"truncated"`
	ProposedCount    int     `json:"proposed_count"`
	// CandidatesWithoutEmbedding counts candidates the similarity service could not score.
	CandidatesWithoutEmbedding int `json:"candidates_without_embedding"`
	// TargetArticleIDs are the adopted targets of this attempt in rank order.
	TargetArticleIDs []string `json:"target_article_ids"`
	EvaluatedAt      string   `json:"evaluated_at"`
}

type connectionJudgedPayload struct {
	OriginArticleID  string `json:"origin_article_id"`
	TargetArticleID  string `json:"target_article_id"`
	ThresholdVersion int    `json:"threshold_version"`
	Judgment         string `json:"judgment"`
	JudgedAt         string `json:"judged_at"`
}

func connectionEvent(userID, tenantID, origin uuid.UUID, eventType, dedupeKey string, at time.Time, payload any) (domain.KnowledgeEvent, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return domain.KnowledgeEvent{}, fmt.Errorf("marshal %s: %w", eventType, err)
	}
	uid := userID
	return domain.KnowledgeEvent{
		EventID:       uuid.New(),
		OccurredAt:    at,
		TenantID:      tenantID,
		UserID:        &uid,
		ActorType:     domain.ActorUser,
		ActorID:       userID.String(),
		EventType:     eventType,
		AggregateType: domain.AggregateReadingConnection,
		AggregateID:   origin.String(),
		DedupeKey:     dedupeKey,
		Payload:       raw,
	}, nil
}

// --- ListArticleConnections ----------------------------------------------

type ListArticleConnectionsUsecase struct {
	deps ConnectionsDeps
}

// NewListArticleConnectionsUsecase panics on a missing dependency when the
// gate is enabled (Rule 8); a disabled gate is a valid, explicit state.
func NewListArticleConnectionsUsecase(deps ConnectionsDeps) *ListArticleConnectionsUsecase {
	deps.validate("ListArticleConnections")
	return &ListArticleConnectionsUsecase{deps: deps}
}

// Execute returns up to three connections for the article, computing and
// recording them on first use. A disabled gate returns nothing and touches no
// downstream service.
func (u *ListArticleConnectionsUsecase) Execute(ctx context.Context, userID, tenantID uuid.UUID, rawArticleID string) ([]ArticleConnectionView, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("%w: user_id is required", domain.ErrInvalidAnnotationInput)
	}
	origin, err := uuid.Parse(rawArticleID)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid article_id", domain.ErrInvalidAnnotationInput)
	}
	if !u.deps.Gate.Enabled {
		return nil, nil
	}

	snap, err := u.deps.Connections.ListReadingConnections(ctx, userID, []uuid.UUID{origin}, u.deps.Gate.ThresholdVersion)
	if err != nil {
		return nil, fmt.Errorf("list reading connections: %w", err)
	}
	if containsUUID(snap.EvaluatedOriginArticleIDs, origin) {
		conns := topConnectionsFromReadModel(snap.Connections, origin)
		if len(conns) == 0 {
			return nil, nil
		}
		reads, err := u.deps.Reads.ListRecentReads(ctx, userID, time.Unix(0, 0).UTC(), u.deps.Now().UTC(), reading_connection_port.MaxCandidates+1)
		if err != nil {
			return nil, fmt.Errorf("list reading sources for read_at: %w", err)
		}
		return u.enrich(ctx, userID, conns, firstReadAtByArticle(reads))
	}

	return u.computeAndRecord(ctx, userID, tenantID, origin)
}

func topConnectionsFromReadModel(all []domain.ReadingConnection, origin uuid.UUID) []domain.ReadingConnection {
	var out []domain.ReadingConnection
	for _, c := range all {
		if c.OriginArticleID == origin && c.TargetArticleID != origin {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rank < out[j].Rank })
	if len(out) > maxConnectionsPerArticle {
		out = out[:maxConnectionsPerArticle]
	}
	return out
}

func (u *ListArticleConnectionsUsecase) computeAndRecord(ctx context.Context, userID, tenantID, origin uuid.UUID) ([]ArticleConnectionView, error) {
	gate := u.deps.Gate
	now := u.deps.Now().UTC()

	reads, err := u.deps.Reads.ListRecentReads(ctx, userID, time.Unix(0, 0).UTC(), now, reading_connection_port.MaxCandidates+1)
	if err != nil {
		return nil, fmt.Errorf("list reading sources for candidates: %w", err)
	}
	// Hitting the fetch cap means older reads were not seen, whether or not the
	// origin was among the rows returned.
	truncated := len(reads) > reading_connection_port.MaxCandidates
	candidates := make([]string, 0, len(reads))
	inSet := make(map[string]bool, len(reads))
	for _, r := range reads {
		if r.ArticleID == origin {
			continue
		}
		id := r.ArticleID.String()
		candidates = append(candidates, id)
		inSet[id] = true
	}
	if len(candidates) > reading_connection_port.MaxCandidates {
		candidates = candidates[:reading_connection_port.MaxCandidates]
		inSet = make(map[string]bool, len(candidates))
		for _, id := range candidates {
			inSet[id] = true
		}
	}

	if len(candidates) == 0 {
		// Nothing to compare against yet; recomputing later is cheap, so leave no record.
		return nil, nil
	}

	res, err := u.deps.Similarity.FindSimilarAmong(ctx, userID.String(), origin.String(), candidates, gate.Representation)
	if err != nil {
		return nil, fmt.Errorf("find similar articles: %w", err)
	}
	if !res.SeedIndexed {
		// Not yet embedded: leave no evaluated record so a later request retries.
		return nil, nil
	}

	picked := make([]reading_connection_port.SimilarArticle, 0, len(res.Results))
	for _, r := range res.Results {
		if r.Similarity >= gate.MinSimilarity && inSet[r.ArticleID] {
			picked = append(picked, r)
		}
	}
	sort.SliceStable(picked, func(i, j int) bool {
		if picked[i].Similarity != picked[j].Similarity {
			return picked[i].Similarity > picked[j].Similarity
		}
		return picked[i].ArticleID < picked[j].ArticleID
	})
	if len(picked) > maxConnectionsPerArticle {
		picked = picked[:maxConnectionsPerArticle]
	}

	conns := make([]domain.ReadingConnection, 0, len(picked))
	for i, p := range picked {
		target, err := uuid.Parse(p.ArticleID)
		if err != nil {
			return nil, fmt.Errorf("similarity result has invalid article id %q: %w", p.ArticleID, err)
		}
		ev, err := connectionEvent(userID, tenantID, origin, domain.EventReadingConnectionProposed,
			fmt.Sprintf("reading.connection_proposed:%s:%s:%s:%d", userID, origin, target, gate.ThresholdVersion), now,
			connectionProposedPayload{
				OriginArticleID:  origin.String(),
				TargetArticleID:  target.String(),
				ThresholdVersion: gate.ThresholdVersion,
				Similarity:       p.Similarity,
				Representation:   gate.Representation,
				Rank:             i + 1,
				ProposedAt:       now.Format(time.RFC3339Nano),
			})
		if err != nil {
			return nil, err
		}
		if _, err := u.deps.Append.AppendKnowledgeEvent(ctx, ev); err != nil {
			return nil, fmt.Errorf("append reading.connection_proposed.v1: %w", err)
		}
		conns = append(conns, domain.ReadingConnection{
			OriginArticleID: origin, TargetArticleID: target, ThresholdVersion: gate.ThresholdVersion,
			Similarity: p.Similarity, Representation: gate.Representation, Rank: i + 1, ProposedAt: now,
		})
	}
	// evaluated is the completion marker: it is written only after every proposed append succeeded.
	targetIDs := make([]string, 0, len(conns))
	for _, c := range conns {
		targetIDs = append(targetIDs, c.TargetArticleID.String())
	}
	if err := u.appendEvaluated(ctx, userID, tenantID, origin, now, evaluation{
		candidateCount: len(candidates), truncated: truncated, withoutEmbedding: res.CandidatesWithoutEmbedding, targets: targetIDs,
	}); err != nil {
		return nil, err
	}
	return u.enrich(ctx, userID, conns, firstReadAtByArticle(reads))
}

type evaluation struct {
	candidateCount   int
	truncated        bool
	withoutEmbedding int
	targets          []string
}

func (u *ListArticleConnectionsUsecase) appendEvaluated(ctx context.Context, userID, tenantID, origin uuid.UUID, now time.Time, e evaluation) error {
	gate := u.deps.Gate
	ev, err := connectionEvent(userID, tenantID, origin, domain.EventReadingConnectionsEvaluated,
		fmt.Sprintf("reading.connections_evaluated:%s:%s:%d", userID, origin, gate.ThresholdVersion), now,
		connectionsEvaluatedPayload{
			OriginArticleID:            origin.String(),
			ThresholdVersion:           gate.ThresholdVersion,
			Representation:             gate.Representation,
			MinSimilarity:              gate.MinSimilarity,
			CandidateCount:             e.candidateCount,
			Truncated:                  e.truncated,
			ProposedCount:              len(e.targets),
			CandidatesWithoutEmbedding: e.withoutEmbedding,
			TargetArticleIDs:           e.targets,
			EvaluatedAt:                now.Format(time.RFC3339Nano),
		})
	if err != nil {
		return err
	}
	if _, err := u.deps.Append.AppendKnowledgeEvent(ctx, ev); err != nil {
		return fmt.Errorf("append reading.connections_evaluated.v1: %w", err)
	}
	return nil
}

func (u *ListArticleConnectionsUsecase) enrich(ctx context.Context, userID uuid.UUID, conns []domain.ReadingConnection, readAt map[uuid.UUID]time.Time) ([]ArticleConnectionView, error) {
	targets := make([]uuid.UUID, 0, len(conns))
	for _, c := range conns {
		targets = append(targets, c.TargetArticleID)
	}
	rows, err := u.deps.Takeaways.ListTakeaways(ctx, userID, reading_curation_port.TakeawayQuery{ArticleIDs: targets, Limit: connectionTakeawayFetchCap})
	if err != nil {
		return nil, fmt.Errorf("list takeaways for connections: %w", err)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].CreatedAt.After(rows[j].CreatedAt) })
	byTarget := make(map[uuid.UUID][]domain.ArticleAnnotation, len(targets))
	for _, a := range rows {
		if a.HiddenAt != nil || len(byTarget[a.ArticleID]) >= maxTakeawaysPerTarget {
			continue
		}
		byTarget[a.ArticleID] = append(byTarget[a.ArticleID], a)
	}

	srcs := enricher{articles: u.deps.Articles}.sources(ctx, userID, targets)
	out := make([]ArticleConnectionView, 0, len(conns))
	for _, c := range conns {
		v := ArticleConnectionView{
			TargetArticleID: c.TargetArticleID,
			Title:           srcs[c.TargetArticleID].Title,
			URL:             srcs[c.TargetArticleID].URL,
			Takeaways:       byTarget[c.TargetArticleID],
			Judgment:        c.Judgment,
		}
		if at, ok := readAt[c.TargetArticleID]; ok {
			at := at
			v.ReadAt = &at
		}
		out = append(out, v)
	}
	return out, nil
}

func firstReadAtByArticle(reads []domain.ReadingSourceEntry) map[uuid.UUID]time.Time {
	m := make(map[uuid.UUID]time.Time, len(reads))
	for _, r := range reads {
		m[r.ArticleID] = r.FirstReadAt
	}
	return m
}

func containsUUID(ids []uuid.UUID, want uuid.UUID) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// --- JudgeArticleConnection ----------------------------------------------

type JudgeArticleConnectionUsecase struct {
	deps ConnectionsDeps
}

func NewJudgeArticleConnectionUsecase(deps ConnectionsDeps) *JudgeArticleConnectionUsecase {
	deps.validate("JudgeArticleConnection")
	return &JudgeArticleConnectionUsecase{deps: deps}
}

// Execute records the caller's verdict on a proposed connection. judgment is
// domain.ConnectionJudgmentConnected or ConnectionJudgmentNotConnected.
func (u *JudgeArticleConnectionUsecase) Execute(ctx context.Context, userID, tenantID uuid.UUID, rawOrigin, rawTarget, judgment, rawClientEventID string) error {
	if !u.deps.Gate.Enabled {
		return domain.ErrReadingConnectionsDisabled
	}
	if userID == uuid.Nil {
		return fmt.Errorf("%w: user_id is required", domain.ErrInvalidAnnotationInput)
	}
	origin, err := uuid.Parse(rawOrigin)
	if err != nil {
		return fmt.Errorf("%w: invalid origin_article_id", domain.ErrInvalidAnnotationInput)
	}
	target, err := uuid.Parse(rawTarget)
	if err != nil {
		return fmt.Errorf("%w: invalid target_article_id", domain.ErrInvalidAnnotationInput)
	}
	if judgment != domain.ConnectionJudgmentConnected && judgment != domain.ConnectionJudgmentNotConnected {
		return fmt.Errorf("%w: judgment must be connected or not_connected", domain.ErrInvalidAnnotationInput)
	}
	if _, err := uuid.Parse(rawClientEventID); err != nil {
		return fmt.Errorf("%w: invalid client_event_id", domain.ErrInvalidAnnotationInput)
	}

	// No read-model existence check: the projector lags the first compute by a
	// tick, and a judged row without a proposal stays unlisted (proposed = FALSE).
	gate := u.deps.Gate
	now := u.deps.Now().UTC()
	ev, err := connectionEvent(userID, tenantID, origin, domain.EventReadingConnectionJudged,
		"reading.connection_judged:"+rawClientEventID, now,
		connectionJudgedPayload{
			OriginArticleID:  origin.String(),
			TargetArticleID:  target.String(),
			ThresholdVersion: gate.ThresholdVersion,
			Judgment:         judgment,
			JudgedAt:         now.Format(time.RFC3339Nano),
		})
	if err != nil {
		return err
	}
	if _, err := u.deps.Append.AppendKnowledgeEvent(ctx, ev); err != nil {
		return fmt.Errorf("append reading.connection_judged.v1: %w", err)
	}
	return nil
}
