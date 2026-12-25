// Package indextest runs the real IndexArticleUsecase on an index of one article kept in memory.
package indextest

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/infra/metrics"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
)

// NewUsecase is the one place where tests build the usecase, on this index or on a database.
func NewUsecase(
	docs domain.RagDocumentRepository, chunks domain.RagChunkRepository, tx domain.TransactionManager,
	encoder domain.VectorEncoder, logger *slog.Logger,
) usecase.IndexArticleUsecase {
	return usecase.NewIndexArticleUsecase(docs, chunks, tx, domain.NewSourceHashPolicy(), domain.NewChunker(), encoder,
		metrics.NewIndexTextDrops(logger, usecase.DropReasons()...))
}

// Index embeds nil interfaces, so a repository call it does not know panics.
type Index struct {
	domain.RagDocumentRepository
	domain.RagChunkRepository

	// BeforeTx runs once, after Upsert looked at the index and before its write transaction begins.
	BeforeTx func()

	doc      *domain.RagDocument
	versions []domain.RagDocumentVersion
	chunks   map[uuid.UUID][]domain.RagChunk
}

// Usecase indexes into x.
func (x *Index) Usecase(encoder domain.VectorEncoder, logger *slog.Logger) usecase.IndexArticleUsecase {
	return NewUsecase(x, x, x, encoder, logger)
}

// Seed stores a version as the release before save times did: it only knows when it was indexed.
func (x *Index) Seed(owner uuid.UUID, title, url, body string, chunker domain.ChunkerVersion, indexedAt time.Time) {
	if x.doc == nil {
		x.doc = &domain.RagDocument{ID: uuid.New(), UserID: &owner}
	}
	v := domain.RagDocumentVersion{
		ID: uuid.New(), DocumentID: x.doc.ID, VersionNumber: len(x.versions) + 1, Title: title, URL: url,
		SourceHash: domain.NewSourceHashPolicy().Compute(title, body), ChunkerVersion: string(chunker), CreatedAt: indexedAt,
	}
	x.versions = append(x.versions, v)
	x.doc.CurrentVersionID = &v.ID
	x.chunks = map[uuid.UUID][]domain.RagChunk{v.ID: {{ID: uuid.New(), VersionID: v.ID, Content: body}}}
}

// Text is what a search finds, or "" when nothing is indexed.
func (x *Index) Text() string {
	if x.doc == nil || x.doc.CurrentVersionID == nil {
		return ""
	}
	var parts []string
	for _, c := range x.chunks[*x.doc.CurrentVersionID] {
		parts = append(parts, c.Content)
	}
	return strings.Join(parts, "\n")
}

// Derivation names the chunker and the embedder the latest version was made with.
func (x *Index) Derivation() (chunker, embedder string) {
	latest := x.versions[len(x.versions)-1]
	return latest.ChunkerVersion, latest.EmbedderVersion
}

func (x *Index) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	if hook := x.BeforeTx; hook != nil {
		x.BeforeTx = nil
		hook()
	}
	return fn(ctx)
}

func (x *Index) GetByArticleID(context.Context, string) (*domain.RagDocument, error) {
	return x.doc, nil
}

func (x *Index) LockOrCreateDocument(_ context.Context, doc *domain.RagDocument) (*domain.RagDocument, error) {
	if x.doc == nil {
		x.doc = doc
	}
	return x.doc, nil
}

func (x *Index) SetTextSavedAt(_ context.Context, versionID uuid.UUID, savedAt time.Time) error {
	for i := range x.versions {
		if x.versions[i].ID == versionID {
			x.versions[i].TextSavedAt = &savedAt
		}
	}
	return nil
}

func (x *Index) GetLatestVersion(context.Context, uuid.UUID) (*domain.RagDocumentVersion, error) {
	latest := x.versions[len(x.versions)-1]
	return &latest, nil
}

func (x *Index) CreateVersion(_ context.Context, v *domain.RagDocumentVersion) error {
	x.versions = append(x.versions, *v)
	return nil
}

func (x *Index) UpdateCurrentVersion(_ context.Context, _, versionID uuid.UUID) error {
	x.doc.CurrentVersionID = &versionID
	return nil
}

func (x *Index) DeleteObsoleteVersions(_ context.Context, _, keep uuid.UUID) error {
	for id := range x.chunks {
		if id != keep {
			delete(x.chunks, id)
		}
	}
	return nil
}

func (x *Index) BulkInsertChunks(_ context.Context, chunks []domain.RagChunk) error {
	if x.chunks == nil {
		x.chunks = map[uuid.UUID][]domain.RagChunk{}
	}
	for _, c := range chunks {
		x.chunks[c.VersionID] = append(x.chunks[c.VersionID], c)
	}
	return nil
}

func (x *Index) GetChunksByVersionID(_ context.Context, id uuid.UUID) ([]domain.RagChunk, error) {
	return x.chunks[id], nil
}

func (x *Index) InsertEvents(context.Context, []domain.RagChunkEvent) error { return nil }
