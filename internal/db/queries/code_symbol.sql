-- name: UpsertCodeSymbol :exec
-- Replace a single symbol's metadata on re-index. (repo_id, path, name) is the
-- natural key; content_hash detects stale rows. Keep ASCII.
INSERT INTO code_symbol (repo_id, path, name, kind, receiver, signature, def_line, end_line, content_hash)
VALUES (sqlc.arg('repo_id'), sqlc.arg('path'), sqlc.arg('name'), sqlc.arg('kind'),
        sqlc.arg('receiver'), sqlc.arg('signature'), sqlc.arg('def_line'),
        sqlc.arg('end_line'), sqlc.arg('content_hash'))
ON CONFLICT (repo_id, path, name) DO UPDATE
SET kind = EXCLUDED.kind,
    receiver = EXCLUDED.receiver,
    signature = EXCLUDED.signature,
    def_line = EXCLUDED.def_line,
    end_line = EXCLUDED.end_line,
    content_hash = EXCLUDED.content_hash;

-- name: InsertCodeEdge :exec
-- Record one call/reference edge. callee_key is empty for unresolved callees;
-- the edge is still kept (for display) but carries only callee_name.
INSERT INTO code_edge (repo_id, caller_key, callee_key, callee_name, line)
VALUES (sqlc.arg('repo_id'), sqlc.arg('caller_key'), sqlc.arg('callee_key'),
        sqlc.arg('callee_name'), sqlc.arg('line'))
ON CONFLICT (repo_id, caller_key, callee_key) DO UPDATE
SET callee_name = EXCLUDED.callee_name,
    line = EXCLUDED.line;

-- name: DeleteCodeSymbolsAndEdgesByRepo :exec
-- Wipe a repo's symbol graph on re-index (CASCADE handles nothing here because
-- edges are not FK-bound to symbols; delete both explicitly).
DELETE FROM code_edge WHERE repo_id = sqlc.arg('repo_id');
DELETE FROM code_symbol WHERE repo_id = sqlc.arg('repo_id');

-- name: GetCodeSymbol :one
SELECT * FROM code_symbol
WHERE repo_id = sqlc.arg('repo_id') AND path = sqlc.arg('path') AND name = sqlc.arg('name');

-- name: ListCodeSymbolsByRepo :many
SELECT * FROM code_symbol WHERE repo_id = sqlc.arg('repo_id') ORDER BY path, name;

-- name: ListCodeSymbolsByPath :many
SELECT * FROM code_symbol WHERE repo_id = sqlc.arg('repo_id') AND path = sqlc.arg('path') ORDER BY name;

-- name: ListDownstreamEdges :many
-- Direct callees of caller_key within a repo (one BFS hop; Go walks further).
SELECT * FROM code_edge
WHERE repo_id = sqlc.arg('repo_id') AND caller_key = sqlc.arg('caller_key');

-- name: ListUpstreamEdges :many
-- Direct callers of callee_key within a repo (one BFS hop; Go walks further).
SELECT * FROM code_edge
WHERE repo_id = sqlc.arg('repo_id') AND callee_key = sqlc.arg('callee_key');
