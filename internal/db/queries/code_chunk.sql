-- name: UpsertCodeRepo :one
-- Create a code repo record or touch its timestamps on re-index. root_path is the
-- natural unique key (one index per filesystem root). Keep ASCII.
INSERT INTO code_repo (root_path, indexed_at, updated_at)
VALUES (sqlc.arg('root_path'), now(), now())
ON CONFLICT (root_path) DO UPDATE
SET indexed_at = now(),
    updated_at = now()
RETURNING *;

-- name: GetCodeRepoByPath :one
SELECT * FROM code_repo WHERE root_path = sqlc.arg('root_path');

-- name: UpdateCodeRepoStats :exec
UPDATE code_repo
SET chunk_count = sqlc.arg('chunk_count'),
    updated_at  = now()
WHERE id = sqlc.arg('id');

-- name: DeleteCodeChunksByRepo :exec
DELETE FROM code_chunk WHERE repo_id = sqlc.arg('repo_id');

-- name: InsertCodeChunk :one
INSERT INTO code_chunk (id, repo_id, path, start_line, end_line, content, content_hash)
VALUES (sqlc.arg('id'), sqlc.arg('repo_id'), sqlc.arg('path'),
        sqlc.arg('start_line'), sqlc.arg('end_line'),
        sqlc.arg('content'), sqlc.arg('content_hash'))
RETURNING *;

-- name: UpsertCodeChunkEmbedding :exec
-- Write or replace the semantic-search vector for one code chunk. model is the
-- vector-space key every KNN query filters on; content_hash detects stale rows
-- whose source chunk changed. Keep ASCII.
INSERT INTO code_chunk_embedding (chunk_id, model, content_hash, embedding)
VALUES (sqlc.arg('chunk_id'), sqlc.arg('model'), sqlc.arg('content_hash'), sqlc.arg('embedding')::vector(1536))
ON CONFLICT (chunk_id) DO UPDATE
SET model        = EXCLUDED.model,
    content_hash = EXCLUDED.content_hash,
    embedding    = EXCLUDED.embedding,
    updated_at   = now();

-- name: SearchCodeChunkEmbeddings :many
-- Vector KNN over code chunk embeddings. WHERE model pins the query to a single
-- vector space so a vector produced by a different model never matches; the HNSW
-- cosine index drives the scan. score is cosine similarity (1 - distance), higher
-- is better, matching the BM25 lane's score orientation for fusion. Optional
-- repo_id filters to one indexed repository. Keep ASCII.
SELECT
    c.id,
    c.repo_id,
    c.path,
    c.start_line,
    c.end_line,
    c.content,
    c.content_hash,
    c.created_at,
    c.updated_at,
    (1 - (e.embedding <=> sqlc.arg('query')::vector(1536)))::double precision AS score
FROM code_chunk_embedding e
JOIN code_chunk c ON c.id = e.chunk_id
WHERE e.model = sqlc.arg('model')
  AND (sqlc.narg('repo_id') IS NULL OR c.repo_id = sqlc.narg('repo_id'))
ORDER BY e.embedding <=> sqlc.arg('query')::vector(1536), c.path ASC, c.start_line ASC
LIMIT sqlc.arg('limit');

-- name: CountCodeChunksByRepo :one
SELECT COALESCE(COUNT(*), 0)::bigint FROM code_chunk WHERE repo_id = sqlc.arg('repo_id');

-- name: ListCodeChunksWithEmbedding :many
-- Full reload of a repo's chunks with their stored embeddings, used to rebuild the
-- in-memory HNSW index after a restart without re-embedding. Keep ASCII.
SELECT
    c.id,
    c.repo_id,
    c.path,
    c.start_line,
    c.end_line,
    c.content,
    c.content_hash,
    e.embedding AS embedding
FROM code_chunk c
JOIN code_chunk_embedding e ON e.chunk_id = c.id
WHERE c.repo_id = sqlc.arg('repo_id')
ORDER BY c.path ASC, c.start_line ASC;
