-- +goose Up
-- Symbol graph for impact analysis. Mirrors code_chunk's repo-scoped,
-- replace-on-reindex pattern: symbols and edges are keyed by (repo_id, path, name)
-- so re-indexing a repo wipes and rewrites its graph atomically (CASCADE).
-- Symbol IDs in the graph are "path:name" (or "path:Receiver.name" for methods),
-- matching internal/codeintel/symbol.Symbol.ID; repo_id scopes them per index.

CREATE TABLE "code_symbol" (
    "repo_id"    uuid NOT NULL REFERENCES "code_repo" ("id") ON DELETE CASCADE,
    "path"       text NOT NULL,
    "name"       text NOT NULL,
    "kind"       text NOT NULL,
    "receiver"   text NOT NULL DEFAULT '',
    "signature"  text NOT NULL DEFAULT '',
    "def_line"   integer NOT NULL DEFAULT 0,
    "end_line"   integer NOT NULL DEFAULT 0,
    "content_hash" text NOT NULL DEFAULT '',
    "created_at" timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY ("repo_id", "path", "name")
);
CREATE INDEX "idx_code_symbol_repo_path" ON "code_symbol" ("repo_id", "path");
CREATE INDEX "idx_code_symbol_name" ON "code_symbol" ("repo_id", "name");

CREATE TABLE "code_edge" (
    "repo_id"     uuid NOT NULL REFERENCES "code_repo" ("id") ON DELETE CASCADE,
    "caller_key"  text NOT NULL,
    "callee_key"  text NOT NULL DEFAULT '',
    "callee_name" text NOT NULL DEFAULT '',
    "line"        integer NOT NULL DEFAULT 0,
    "created_at"  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY ("repo_id", "caller_key", "callee_key")
);
CREATE INDEX "idx_code_edge_callee" ON "code_edge" ("repo_id", "callee_key");
CREATE INDEX "idx_code_edge_caller" ON "code_edge" ("repo_id", "caller_key");

-- +goose Down
DROP TABLE IF EXISTS "code_edge";
DROP TABLE IF EXISTS "code_symbol";
