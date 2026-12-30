package domain

import (
	"context"

	"github.com/google/uuid"
)

// AIMaterialHostsClient fetches hosts whose text automatic AI features may use.
type AIMaterialHostsClient interface {
	ListAIMaterialHosts(ctx context.Context) ([]string, error)
}

// AIMaterialSyncRepository updates rag_documents.ai_material from an allowed host list.
type AIMaterialSyncRepository interface {
	SyncAIMaterialHosts(ctx context.Context, hosts []string) (int64, error)
}

// AIMaterialArticleFilter reports which article IDs are marked ai_material = true for a user.
type AIMaterialArticleFilter interface {
	FilterAIMaterialArticleIDs(ctx context.Context, articleIDs []string, userID uuid.UUID) (map[string]bool, error)
}
