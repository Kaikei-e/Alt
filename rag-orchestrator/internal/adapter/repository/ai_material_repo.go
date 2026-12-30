package repository

import (
	"context"
	"fmt"

	"rag-orchestrator/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type aiMaterialRepository struct {
	pool *pgxpool.Pool
}

var (
	_ domain.AIMaterialSyncRepository = (*aiMaterialRepository)(nil)
	_ domain.AIMaterialArticleFilter  = (*aiMaterialRepository)(nil)
)

// NewAIMaterialRepository creates a repository for rag_documents.ai_material sync and filtering.
func NewAIMaterialRepository(pool *pgxpool.Pool) *aiMaterialRepository {
	return &aiMaterialRepository{pool: pool}
}

func (r *aiMaterialRepository) getExecutor(ctx context.Context) dbExecutor {
	tx := ExtractTx(ctx)
	if tx != nil {
		return tx
	}
	return r.pool
}

// SyncAIMaterialHosts sets rag_documents.ai_material from the current version URL host.
func (r *aiMaterialRepository) SyncAIMaterialHosts(ctx context.Context, hosts []string) (int64, error) {
	const query = `
		UPDATE rag_documents d
		SET ai_material = next_val.allowed,
		    updated_at = NOW()
		FROM (
			SELECT
				d2.id,
				COALESCE(
					substring(lower(v.url) from '^[a-z][a-z0-9+.-]*://(?:[^/?#@]*@)?([^/?#:]+)') = ANY($1::text[]),
					false
				) AS allowed
			FROM rag_documents d2
			LEFT JOIN rag_document_versions v ON v.id = d2.current_version_id
		) AS next_val
		WHERE d.id = next_val.id
		  AND d.ai_material IS DISTINCT FROM next_val.allowed
	`
	tag, err := r.getExecutor(ctx).Exec(ctx, query, hosts)
	if err != nil {
		return 0, fmt.Errorf("failed to sync ai_material hosts: %w", err)
	}
	return tag.RowsAffected(), nil
}

// FilterAIMaterialArticleIDs returns the subset of articleIDs marked ai_material = true for userID.
func (r *aiMaterialRepository) FilterAIMaterialArticleIDs(ctx context.Context, articleIDs []string, userID uuid.UUID) (map[string]bool, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("aiMaterialRepository.FilterAIMaterialArticleIDs: user_id is required")
	}
	if len(articleIDs) == 0 {
		return map[string]bool{}, nil
	}

	const query = `
		SELECT d.article_id
		FROM rag_documents d
		WHERE d.article_id = ANY($1)
		  AND d.user_id = $2
		  AND d.ai_material
	`
	rows, err := r.getExecutor(ctx).Query(ctx, query, articleIDs, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to filter ai_material article ids: %w", err)
	}
	defer rows.Close()

	allowed := make(map[string]bool)
	for rows.Next() {
		var articleID string
		if err := rows.Scan(&articleID); err != nil {
			return nil, fmt.Errorf("failed to scan ai_material article id: %w", err)
		}
		allowed[articleID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ai_material rows error: %w", err)
	}
	return allowed, nil
}
