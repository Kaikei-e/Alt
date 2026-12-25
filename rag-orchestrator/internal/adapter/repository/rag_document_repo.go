package repository

import (
	"context"
	"errors"
	"fmt"
	"rag-orchestrator/internal/domain"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ragDocumentRepository struct {
	pool *pgxpool.Pool
}

// NewRagDocumentRepository creates a new RagDocumentRepository.
func NewRagDocumentRepository(pool *pgxpool.Pool) domain.RagDocumentRepository {
	return &ragDocumentRepository{pool: pool}
}

func (r *ragDocumentRepository) getExecutor(ctx context.Context) interface {
	QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row
	Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error)
} {
	tx := ExtractTx(ctx)
	if tx != nil {
		return tx
	}
	return r.pool
}

func (r *ragDocumentRepository) GetByArticleID(ctx context.Context, articleID string) (*domain.RagDocument, error) {
	query := `
		SELECT id, article_id, user_id, current_version_id, created_at, updated_at
		FROM rag_documents
		WHERE article_id = $1
	`
	row := r.getExecutor(ctx).QueryRow(ctx, query, articleID)

	var doc domain.RagDocument
	err := row.Scan(&doc.ID, &doc.ArticleID, &doc.UserID, &doc.CurrentVersionID, &doc.CreatedAt, &doc.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to scan document: %w", err)
	}
	return &doc, nil
}

func (r *ragDocumentRepository) LockOrCreateDocument(ctx context.Context, doc *domain.RagDocument) (*domain.RagDocument, error) {
	// DO NOTHING would neither lock nor return the row of a document that already exists.
	query := `
		INSERT INTO rag_documents (id, article_id, user_id, current_version_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (article_id) DO UPDATE SET article_id = EXCLUDED.article_id
		RETURNING id, article_id, user_id, current_version_id, created_at, updated_at
	`
	row := r.getExecutor(ctx).QueryRow(ctx, query, doc.ID, doc.ArticleID, doc.UserID, doc.CurrentVersionID, doc.CreatedAt, doc.UpdatedAt)

	var stored domain.RagDocument
	if err := row.Scan(&stored.ID, &stored.ArticleID, &stored.UserID, &stored.CurrentVersionID, &stored.CreatedAt, &stored.UpdatedAt); err != nil {
		return nil, fmt.Errorf("failed to lock or insert document: %w", err)
	}
	return &stored, nil
}

func (r *ragDocumentRepository) UpdateCurrentVersion(ctx context.Context, docID uuid.UUID, versionID uuid.UUID) error {
	query := `
		UPDATE rag_documents
		SET current_version_id = $1, updated_at = NOW()
		WHERE id = $2
	`
	_, err := r.getExecutor(ctx).Exec(ctx, query, versionID, docID)
	if err != nil {
		return fmt.Errorf("failed to update current version: %w", err)
	}
	return nil
}

func (r *ragDocumentRepository) SetDocumentOwner(ctx context.Context, docID uuid.UUID, userID uuid.UUID) error {
	query := `
		UPDATE rag_documents
		SET user_id = $1, updated_at = NOW()
		WHERE id = $2
	`
	_, err := r.getExecutor(ctx).Exec(ctx, query, userID, docID)
	if err != nil {
		return fmt.Errorf("failed to set document owner: %w", err)
	}
	return nil
}

func (r *ragDocumentRepository) BackfillOwnerIfNull(ctx context.Context, articleID string, userID uuid.UUID) (bool, bool, error) {
	tag, err := r.getExecutor(ctx).Exec(ctx, `
		UPDATE rag_documents
		SET user_id = $1, updated_at = NOW()
		WHERE article_id = $2 AND user_id IS NULL
	`, userID, articleID)
	if err != nil {
		return false, false, fmt.Errorf("failed to backfill owner for article %s: %w", articleID, err)
	}
	if tag.RowsAffected() > 0 {
		return true, false, nil
	}

	var dummy int
	err = r.getExecutor(ctx).QueryRow(ctx, `
		SELECT 1 FROM rag_documents WHERE article_id = $1
	`, articleID).Scan(&dummy)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("failed to check existing owner for article %s: %w", articleID, err)
	}

	return false, true, nil
}

func (r *ragDocumentRepository) GetLatestVersion(ctx context.Context, docID uuid.UUID) (*domain.RagDocumentVersion, error) {
	query := `
		SELECT id, document_id, version_number, title, url, source_hash, chunker_version, embedder_version, created_at, text_saved_at
		FROM rag_document_versions
		WHERE document_id = $1
		ORDER BY version_number DESC
		LIMIT 1
	`
	row := r.getExecutor(ctx).QueryRow(ctx, query, docID)

	var ver domain.RagDocumentVersion
	var title, url pgtype.Text
	err := row.Scan(&ver.ID, &ver.DocumentID, &ver.VersionNumber, &title, &url, &ver.SourceHash, &ver.ChunkerVersion, &ver.EmbedderVersion, &ver.CreatedAt, &ver.TextSavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to scan version: %w", err)
	}

	ver.Title = title.String
	ver.URL = url.String

	return &ver, nil
}

func (r *ragDocumentRepository) GetVersionByID(ctx context.Context, versionID uuid.UUID) (*domain.RagDocumentVersion, error) {
	query := `
		SELECT id, document_id, version_number, title, url, source_hash, chunker_version, embedder_version, created_at, text_saved_at
		FROM rag_document_versions
		WHERE id = $1
	`
	row := r.getExecutor(ctx).QueryRow(ctx, query, versionID)

	var ver domain.RagDocumentVersion
	var title, url pgtype.Text
	err := row.Scan(&ver.ID, &ver.DocumentID, &ver.VersionNumber, &title, &url, &ver.SourceHash, &ver.ChunkerVersion, &ver.EmbedderVersion, &ver.CreatedAt, &ver.TextSavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to scan version by id: %w", err)
	}

	ver.Title = title.String
	ver.URL = url.String

	return &ver, nil
}

func (r *ragDocumentRepository) CreateVersion(ctx context.Context, version *domain.RagDocumentVersion) error {
	query := `
		INSERT INTO rag_document_versions (id, document_id, version_number, title, url, source_hash, chunker_version, embedder_version, created_at, text_saved_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`
	_, err := r.getExecutor(ctx).Exec(ctx, query, version.ID, version.DocumentID, version.VersionNumber, version.Title, version.URL, version.SourceHash, version.ChunkerVersion, version.EmbedderVersion, version.CreatedAt, version.TextSavedAt)
	if err != nil {
		return fmt.Errorf("failed to insert version: %w", err)
	}
	return nil
}

func (r *ragDocumentRepository) SetTextSavedAt(ctx context.Context, versionID uuid.UUID, savedAt time.Time) error {
	query := `
		UPDATE rag_document_versions
		SET text_saved_at = $2
		WHERE id = $1
	`
	if _, err := r.getExecutor(ctx).Exec(ctx, query, versionID, savedAt); err != nil {
		return fmt.Errorf("failed to set text save time: %w", err)
	}
	return nil
}

func (r *ragDocumentRepository) DeleteObsoleteVersions(ctx context.Context, docID uuid.UUID, keepVersionID uuid.UUID) error {
	query := `
		DELETE FROM rag_document_versions
		WHERE document_id = $1 AND id <> $2
	`
	_, err := r.getExecutor(ctx).Exec(ctx, query, docID, keepVersionID)
	if err != nil {
		return fmt.Errorf("failed to delete obsolete versions: %w", err)
	}
	return nil
}
