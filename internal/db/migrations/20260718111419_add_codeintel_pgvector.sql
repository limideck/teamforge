-- +goose Up
-- Code-intelligence persistence. Mirrors the semantic-search sidecar pattern used
-- by ctx_message_embedding: the vector lives in a sidecar table keyed by the source
-- row so re-embedding never rewrites the chunk, and CASCADE cleans it up with the
-- chunk. TeamForge commits to a single configured embedding model whose output is
-- 1536-dimensional; the HNSW index needs a fixed dimension, so model switches are a
-- migration + full re-index. model records which model produced the row;
-- content_hash detects stale chunks that need re-embedding.

CREATE TABLE "code_repo" (
    "id"          uuid PRIMARY KEY DEFAULT uuidv7(),
    "root_path"   text NOT NULL,
    "chunk_count" integer NOT NULL DEFAULT 0,
    "indexed_at"  timestamptz,
    "created_at"  timestamptz NOT NULL DEFAULT now(),
    "updated_at"  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT "code_repo_root_path_key" UNIQUE ("root_path")
);

CREATE TABLE "code_chunk" (
    "id"           uuid PRIMARY KEY DEFAULT uuidv7(),
    "repo_id"      uuid NOT NULL REFERENCES "code_repo" ("id") ON DELETE CASCADE,
    "path"         text NOT NULL,
    "start_line"   integer NOT NULL DEFAULT 0,
    "end_line"     integer NOT NULL DEFAULT 0,
    "content"      text NOT NULL,
    "content_hash" text NOT NULL,
    "created_at"   timestamptz NOT NULL DEFAULT now(),
    "updated_at"   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX "idx_code_chunk_repo_id" ON "code_chunk" ("repo_id");
CREATE INDEX "idx_code_chunk_path" ON "code_chunk" ("repo_id", "path");

CREATE TABLE "code_chunk_embedding" (
    "chunk_id"     uuid NOT NULL,
    "model"        text NOT NULL,
    "content_hash" bytea NOT NULL,
    "embedding"    vector(1536) NOT NULL,
    "created_at"   timestamptz NOT NULL DEFAULT now(),
    "updated_at"   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY ("chunk_id"),
    CONSTRAINT "code_chunk_embedding_chunk_id_fkey" FOREIGN KEY ("chunk_id") REFERENCES "code_chunk" ("id") ON UPDATE NO ACTION ON DELETE CASCADE
);
CREATE INDEX "idx_code_chunk_embedding_hnsw" ON "code_chunk_embedding" USING hnsw ("embedding" vector_cosine_ops);

-- +goose Down
DROP TABLE IF EXISTS "code_chunk_embedding";
DROP TABLE IF EXISTS "code_chunk";
DROP TABLE IF EXISTS "code_repo";
