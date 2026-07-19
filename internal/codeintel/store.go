package codeintel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/limideck/teamforge/internal/embedding"
	"github.com/limideck/teamforge/pkg/db/sqlc"
)

// VectorStore persists code chunks and their embeddings so an index survives a
// process restart. During the refactor phase the in-memory HNSW index remains the
// hot path for queries; the store is the authoritative, durable copy that the
// index is rebuilt from on startup.
type VectorStore interface {
	// UpsertRepo returns the repo id for rootPath, creating it on first use.
	UpsertRepo(ctx context.Context, rootPath string) (string, error)
	// WriteChunks replaces every chunk (and its embedding) for repoID with the
	// supplied set, embedding each via embed.
	WriteChunks(ctx context.Context, repoID, model string, chunks []Chunk, embed func(context.Context, string) ([]float32, error)) error
	// LoadChunks returns stored chunks with their embeddings for repoID, used to
	// rebuild the in-memory index after a restart without re-embedding.
	LoadChunks(ctx context.Context, repoID string) ([]StoredChunk, error)
	// RepoIDByPath returns the repo id for rootPath, or "" if not indexed yet.
	RepoIDByPath(ctx context.Context, rootPath string) (string, error)
	// Close releases store resources.
	Close() error
}

// StoredChunk is a chunk persisted in PostgreSQL, carrying its embedding so the
// in-memory HNSW index can be rebuilt without re-embedding.
type StoredChunk struct {
	Path      string
	Content   string
	StartLine int
	EndLine   int
	Embedding []float32
}

// pgStore is the PostgreSQL (pgvector) implementation of VectorStore.
type pgStore struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

// NewPGStore builds a pgvector-backed store over the shared PostgreSQL pool.
func NewPGStore(pool *pgxpool.Pool) VectorStore {
	return &pgStore{pool: pool, q: sqlc.New(pool)}
}

func (s *pgStore) UpsertRepo(ctx context.Context, rootPath string) (string, error) {
	repo, err := s.q.UpsertCodeRepo(ctx, rootPath)
	if err != nil {
		return "", fmt.Errorf("codeintel: upsert repo: %w", err)
	}
	return repo.ID, nil
}

func (s *pgStore) RepoIDByPath(ctx context.Context, rootPath string) (string, error) {
	repo, err := s.q.GetCodeRepoByPath(ctx, rootPath)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("codeintel: get repo: %w", err)
	}
	return repo.ID, nil
}

func (s *pgStore) WriteChunks(ctx context.Context, repoID, model string, chunks []Chunk, embed func(context.Context, string) ([]float32, error)) error {
	if _, err := uuid.Parse(repoID); err != nil {
		return fmt.Errorf("codeintel: invalid repo id %q: %w", repoID, err)
	}
	// Replace the repo's chunks wholesale; CASCADE drops the old embeddings.
	if err := s.q.DeleteCodeChunksByRepo(ctx, repoID); err != nil {
		return fmt.Errorf("codeintel: delete old chunks: %w", err)
	}

	for _, c := range chunks {
		vec, err := embed(ctx, c.Content)
		if err != nil {
			slog.Warn("codeintel: skip chunk embedding on write", "path", c.Path, "err", err)
			continue
		}
		storage, err := embedding.ToStorageVector(vec, true)
		if err != nil {
			slog.Warn("codeintel: skip chunk, bad vector dim", "path", c.Path, "err", err)
			continue
		}
		hash := hashChunk(c.Content)
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("codeintel: new chunk id: %w", err)
		}
		row, err := s.q.InsertCodeChunk(ctx, sqlc.InsertCodeChunkParams{
			ID:          id.String(),
			RepoID:      repoID,
			Path:        c.Path,
			StartLine:   int32(c.StartLine),
			EndLine:     int32(c.EndLine),
			Content:     c.Content,
			ContentHash: hash,
		})
		if err != nil {
			return fmt.Errorf("codeintel: insert chunk: %w", err)
		}
		if err := s.q.UpsertCodeChunkEmbedding(ctx, sqlc.UpsertCodeChunkEmbeddingParams{
			ChunkID:     row.ID,
			Model:       model,
			ContentHash: []byte(hash),
			Embedding:   pgvector.NewVector(storage),
		}); err != nil {
			return fmt.Errorf("codeintel: upsert embedding: %w", err)
		}
	}

	count, err := s.q.CountCodeChunksByRepo(ctx, repoID)
	if err != nil {
		return fmt.Errorf("codeintel: count chunks: %w", err)
	}
	if err := s.q.UpdateCodeRepoStats(ctx, sqlc.UpdateCodeRepoStatsParams{
		ID:         repoID,
		ChunkCount: int32(count),
	}); err != nil {
		return fmt.Errorf("codeintel: update repo stats: %w", err)
	}
	return nil
}

func (s *pgStore) LoadChunks(ctx context.Context, repoID string) ([]StoredChunk, error) {
	rows, err := s.q.ListCodeChunksWithEmbedding(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("codeintel: load chunks: %w", err)
	}
	out := make([]StoredChunk, 0, len(rows))
	for _, r := range rows {
		out = append(out, StoredChunk{
			Path:      r.Path,
			Content:   r.Content,
			StartLine: int(r.StartLine),
			EndLine:   int(r.EndLine),
			Embedding: r.Embedding.Slice(),
		})
	}
	return out, nil
}

func (s *pgStore) Close() error { return nil }

// hashChunk returns a stable content hash used to detect changed chunks.
func hashChunk(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

var _ VectorStore = (*pgStore)(nil)
