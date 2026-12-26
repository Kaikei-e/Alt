package alt_db

import (
	"alt/domain"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
)

// CreateSummaryVersion inserts a new summary version.
func (r *SummaryRepository) CreateSummaryVersion(ctx context.Context, sv domain.SummaryVersion) error {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.CreateSummaryVersion")
	defer span.End()

	return insertSummaryVersion(ctx, r.pool, sv)
}

// SaveVersionedArticleSummary saves a summary together with the version row that the event relay works from.
func (r *SummaryRepository) SaveVersionedArticleSummary(ctx context.Context, articleTitle string, sv domain.SummaryVersion) error {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.SaveVersionedArticleSummary")
	defer span.End()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("SaveVersionedArticleSummary begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := upsertArticleSummary(ctx, tx, sv.ArticleID.String(), sv.UserID.String(), articleTitle, sv.SummaryText); err != nil {
		return err
	}
	if err := insertSummaryVersion(ctx, tx, sv); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("SaveVersionedArticleSummary commit: %w", err)
	}
	return nil
}

func insertSummaryVersion(ctx context.Context, db execer, sv domain.SummaryVersion) error {
	query := `INSERT INTO summary_versions
		(summary_version_id, article_id, user_id, generated_at,
		 model, prompt_version, input_hash, quality_score,
		 summary_text, superseded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`

	_, err := db.Exec(ctx, query,
		sv.SummaryVersionID, sv.ArticleID, sv.UserID, sv.GeneratedAt,
		sv.Model, sv.PromptVersion, sv.InputHash, sv.QualityScore,
		sv.SummaryText, sv.SupersededBy,
	)
	if err != nil {
		return fmt.Errorf("CreateSummaryVersion: %w", err)
	}

	return nil
}

// ListOwedSummaryVersions offers only the newest version of an article: Home keeps the last text it reads.
func (r *SummaryRepository) ListOwedSummaryVersions(ctx context.Context, limit int) ([]domain.OwedSummaryVersion, error) {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.ListOwedSummaryVersions")
	defer span.End()

	rows, err := r.pool.Query(ctx, `SELECT v.summary_version_id, v.article_id, v.user_id, v.generated_at,
			v.model, v.prompt_version, v.quality_score, v.summary_text,
			a.title, s.summary_japanese, p.summary_version_id, p.summary_text
		FROM summary_versions v
		JOIN article_summaries s ON s.article_id = v.article_id AND s.user_id = v.user_id
		JOIN articles a ON a.id = v.article_id
		LEFT JOIN LATERAL (
			SELECT o.summary_version_id, o.summary_text FROM summary_versions o
			WHERE o.article_id = v.article_id AND o.user_id = v.user_id
			  AND (o.generated_at, o.summary_version_id) < (v.generated_at, v.summary_version_id)
			ORDER BY o.generated_at DESC, o.summary_version_id DESC
			LIMIT 1
		) p ON true
		WHERE v.event_settled_at IS NULL AND v.superseded_by IS NULL
		  AND NOT EXISTS (
			SELECT 1 FROM summary_versions n
			WHERE n.article_id = v.article_id AND n.user_id = v.user_id
			  AND (n.generated_at, n.summary_version_id) > (v.generated_at, v.summary_version_id)
		  )
		ORDER BY v.generated_at DESC, v.summary_version_id DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("ListOwedSummaryVersions: %w", err)
	}
	defer rows.Close()

	var owed []domain.OwedSummaryVersion
	for rows.Next() {
		var v domain.OwedSummaryVersion
		var previousID *uuid.UUID
		var previousText *string
		if err := rows.Scan(
			&v.SummaryVersionID, &v.ArticleID, &v.UserID, &v.GeneratedAt,
			&v.Model, &v.PromptVersion, &v.QualityScore, &v.SummaryText,
			&v.ArticleTitle, &v.SavedText, &previousID, &previousText,
		); err != nil {
			return nil, fmt.Errorf("ListOwedSummaryVersions scan: %w", err)
		}
		if previousID != nil && previousText != nil {
			v.Previous = &domain.SummaryVersion{SummaryVersionID: *previousID, SummaryText: *previousText}
		}
		owed = append(owed, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ListOwedSummaryVersions rows: %w", err)
	}
	return owed, nil
}

// SettleSummaryVersionEvent records that nothing more has to be sent for a version.
func (r *SummaryRepository) SettleSummaryVersionEvent(ctx context.Context, summaryVersionID uuid.UUID) error {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.SettleSummaryVersionEvent")
	defer span.End()

	if _, err := r.pool.Exec(ctx, `UPDATE summary_versions SET event_settled_at = now()
		WHERE summary_version_id = $1 AND event_settled_at IS NULL`, summaryVersionID); err != nil {
		return fmt.Errorf("SettleSummaryVersionEvent: %w", err)
	}
	return nil
}

// MarkSummaryVersionSuperseded points every summary version of an article that
// is older than newVersionID at it. Returns the newest version it superseded,
// or nil when the new one arrived already beaten and superseded nothing.
//
// The select-then-update pair runs inside a transaction guarded by a
// per-article pg_advisory_xact_lock. Without it, two summary versions
// created back-to-back for the same article can each run this method
// concurrently and read a "prev" the other is about to change: row-level
// UPDATE locking alone does not serialize them, because the candidate row
// sets are computed before either UPDATE runs. The advisory lock is keyed on
// article_id (not on the changing set of non-superseded rows) so the second
// call fully waits for the first transaction to commit before it reads.
//
// Serializing is necessary but not sufficient. The predicate below compares
// generation age, and the earlier "everything that is not me" form is what
// made two serialized calls undo each other: each superseded the other's row,
// and the article ended up with every version pointing at a successor and no
// current summary at all.
func (r *SummaryRepository) MarkSummaryVersionSuperseded(ctx context.Context, articleID uuid.UUID, newVersionID uuid.UUID, userID uuid.UUID) (*domain.SummaryVersion, error) {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.MarkSummaryVersionSuperseded")
	defer span.End()

	if userID == uuid.Nil {
		return nil, errors.New("user id is required")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("MarkSummaryVersionSuperseded begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1::text))", articleID); err != nil {
		return nil, fmt.Errorf("MarkSummaryVersionSuperseded advisory lock: %w", err)
	}

	// Age of the incoming version, read under the lock. A caller naming a
	// version that does not exist is a wiring fault, and answering it with a
	// silent no-op would leave the article's summary frozen with nothing said.
	var newGeneratedAt time.Time
	err = tx.QueryRow(ctx,
		`SELECT generated_at FROM summary_versions WHERE summary_version_id = $1 AND user_id = $2`,
		newVersionID, userID).Scan(&newGeneratedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("MarkSummaryVersionSuperseded: summary version %s does not exist", newVersionID)
		}
		return nil, fmt.Errorf("MarkSummaryVersionSuperseded read new version: %w", err)
	}

	// A version can arrive after a newer one has already won. It loses, and
	// says so by pointing at the winner, so the article leaves this
	// transaction with exactly one version that no other supersedes.
	var winner uuid.UUID
	err = tx.QueryRow(ctx, `SELECT summary_version_id FROM summary_versions
		WHERE article_id = $1 AND user_id = $2 AND superseded_by IS NULL
		  AND (generated_at, summary_version_id) > ($3, $4)
		ORDER BY generated_at DESC, summary_version_id DESC
		LIMIT 1`, articleID, userID, newGeneratedAt, newVersionID).Scan(&winner)
	switch {
	case err == nil:
		if _, err := tx.Exec(ctx, `UPDATE summary_versions SET superseded_by = $1
			WHERE summary_version_id = $2 AND user_id = $3 AND superseded_by IS NULL`, winner, newVersionID, userID); err != nil {
			return nil, fmt.Errorf("MarkSummaryVersionSuperseded yield to newer: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("MarkSummaryVersionSuperseded commit: %w", err)
		}
		// Superseded nothing, so it has no predecessor to announce.
		return nil, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("MarkSummaryVersionSuperseded select newer: %w", err)
	}

	const olderThanNew = `article_id = $1 AND user_id = $2 AND superseded_by IS NULL
		AND (generated_at, summary_version_id) < ($3, $4)`

	var prev domain.SummaryVersion
	err = tx.QueryRow(ctx, `SELECT summary_version_id, article_id, user_id, generated_at,
		model, prompt_version, input_hash, quality_score,
		summary_text, superseded_by
		FROM summary_versions
		WHERE `+olderThanNew+`
		ORDER BY generated_at DESC, summary_version_id DESC
		LIMIT 1`, articleID, userID, newGeneratedAt, newVersionID).Scan(
		&prev.SummaryVersionID, &prev.ArticleID, &prev.UserID, &prev.GeneratedAt,
		&prev.Model, &prev.PromptVersion, &prev.InputHash, &prev.QualityScore,
		&prev.SummaryText, &prev.SupersededBy,
	)
	switch {
	case err == nil:
		if _, err := tx.Exec(ctx, `UPDATE summary_versions
			SET superseded_by = $5
			WHERE `+olderThanNew, articleID, userID, newGeneratedAt, newVersionID, newVersionID); err != nil {
			return nil, fmt.Errorf("MarkSummaryVersionSuperseded update: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("MarkSummaryVersionSuperseded commit: %w", err)
		}
		return &prev, nil
	case errors.Is(err, pgx.ErrNoRows):
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("MarkSummaryVersionSuperseded commit: %w", err)
		}
		return nil, nil // First version of this article; nothing to supersede.
	default:
		return nil, fmt.Errorf("MarkSummaryVersionSuperseded select: %w", err)
	}
}

// GetSummaryVersionByID returns a specific summary version by its ID scoped to userID.
// This is reproject-safe: replaying an old event will always fetch the correct version.
func (r *SummaryRepository) GetSummaryVersionByID(ctx context.Context, summaryVersionID, userID uuid.UUID) (domain.SummaryVersion, error) {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.GetSummaryVersionByID")
	defer span.End()

	if userID == uuid.Nil {
		return domain.SummaryVersion{}, errors.New("user id is required")
	}

	var sv domain.SummaryVersion
	query := `SELECT summary_version_id, article_id, user_id, generated_at,
		model, prompt_version, input_hash, quality_score,
		summary_text, superseded_by
		FROM summary_versions
		WHERE summary_version_id = $1 AND user_id = $2`
	err := r.pool.QueryRow(ctx, query, summaryVersionID, userID).Scan(
		&sv.SummaryVersionID, &sv.ArticleID, &sv.UserID, &sv.GeneratedAt,
		&sv.Model, &sv.PromptVersion, &sv.InputHash, &sv.QualityScore,
		&sv.SummaryText, &sv.SupersededBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SummaryVersion{}, fmt.Errorf("no summary version found for id %s", summaryVersionID)
		}
		return domain.SummaryVersion{}, fmt.Errorf("GetSummaryVersionByID: %w", err)
	}

	return sv, nil
}

// GetLatestSummaryVersionForUser returns the latest non-superseded summary version for an article scoped to userID.
func (r *SummaryRepository) GetLatestSummaryVersionForUser(ctx context.Context, articleID uuid.UUID, userID *uuid.UUID) (domain.SummaryVersion, error) {
	ctx, span := otel.Tracer("alt-backend").Start(ctx, "db.GetLatestSummaryVersion")
	defer span.End()

	if userID == nil || *userID == uuid.Nil {
		return domain.SummaryVersion{}, errors.New("user id is required")
	}

	var sv domain.SummaryVersion
	query := `SELECT summary_version_id, article_id, user_id, generated_at,
		model, prompt_version, input_hash, quality_score,
		summary_text, superseded_by
		FROM summary_versions
		WHERE article_id = $1 AND user_id = $2 AND superseded_by IS NULL
		ORDER BY generated_at DESC
		LIMIT 1`
	err := r.pool.QueryRow(ctx, query, articleID, *userID).Scan(
		&sv.SummaryVersionID, &sv.ArticleID, &sv.UserID, &sv.GeneratedAt,
		&sv.Model, &sv.PromptVersion, &sv.InputHash, &sv.QualityScore,
		&sv.SummaryText, &sv.SupersededBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SummaryVersion{}, fmt.Errorf("no summary version found for article %s", articleID)
		}
		return domain.SummaryVersion{}, fmt.Errorf("GetLatestSummaryVersion: %w", err)
	}

	return sv, nil
}
