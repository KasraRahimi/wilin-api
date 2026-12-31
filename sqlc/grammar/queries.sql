-- name: Create :execresult
INSERT INTO grammar_versions (content, user_id) VALUES (?, ?);

-- name: ReadNewest :one
SELECT * FROM grammar_versions ORDER BY id DESC LIMIT 1;

-- Makes a second save wait until the first one is done
-- name: LockNewestID :one
SELECT id FROM grammar_versions ORDER BY id DESC LIMIT 1 FOR UPDATE;

-- name: ReadByID :one
SELECT * FROM grammar_versions WHERE id = ? LIMIT 1;

-- name: ReadAll :many
SELECT grammar_versions.id, grammar_versions.saved_at, users.username
FROM grammar_versions
LEFT JOIN users ON users.id = grammar_versions.user_id
ORDER BY grammar_versions.id DESC;

-- Ids can have gaps, so the oldest row to keep is found by counting rows
-- name: ReadOldestKeptID :one
SELECT id FROM grammar_versions ORDER BY id DESC LIMIT 1 OFFSET ?;

-- name: DeleteOlderThan :execresult
DELETE FROM grammar_versions WHERE id < ?;
