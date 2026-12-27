-- An approved word only ever has approved sources, but a proposal can be built on one.
-- What is public must therefore come from ReadApprovedLinks, never from ReadAllLinks.

-- name: ReadApprovedLinks :many
SELECT d.word_id, d.source_id
FROM derivations d
    JOIN kalan w ON w.id = d.word_id
    JOIN kalan s ON s.id = d.source_id
WHERE
    w.is_approved
    AND s.is_approved
ORDER BY d.word_id, d.position;

-- name: ReadAllLinks :many
SELECT word_id, source_id FROM derivations ORDER BY word_id, position;

-- name: ReadWords :many
SELECT id, entry, pos, gloss, is_approved, proposed_by
FROM kalan
WHERE
    id IN (sqlc.slice (ids));

-- name: ReadSources :many
SELECT d.word_id, d.source_id, d.affix, s.entry, s.gloss
FROM derivations d
    JOIN kalan s ON s.id = d.source_id
WHERE
    d.word_id IN (sqlc.slice (ids))
ORDER BY d.word_id, d.position;

-- name: CountPendingSources :one
SELECT COUNT(*)
FROM derivations d
    JOIN kalan s ON s.id = d.source_id
WHERE
    d.word_id = ?
    AND NOT s.is_approved;

-- name: CreateLink :exec
INSERT INTO
    derivations (word_id, source_id, position, affix)
VALUES (?, ?, ?, ?);

-- name: DeleteLinks :exec
DELETE FROM derivations WHERE word_id = ?;
