-- Every query here must check is_approved. The rows that aren't approved are proposals,
-- which belong to sqlc/proposal/queries.sql and must never be public.

-- name: CreateKalan :execresult
INSERT INTO kalan (entry, pos, gloss, notes, is_approved) VALUES (?, ?, ?, ?, TRUE);

-- name: ReadKalan :many
SELECT id, entry, pos, gloss, notes FROM kalan WHERE is_approved ORDER BY id;

-- name: ReadKalanByEntry :one
SELECT id, entry, pos, gloss, notes FROM kalan WHERE entry = ? AND is_approved LIMIT 1;

-- name: ReadKalanById :one
SELECT id, entry, pos, gloss, notes FROM kalan WHERE id = ? AND is_approved LIMIT 1;

-- name: ReadKalanBySearch :many
SELECT id, entry, pos, gloss, notes
FROM kalan
WHERE is_approved
    -- These brackets matter: without them, a proposal matching any OR would show up
    AND (
        (
            sqlc.arg (isEntry) = True
            AND entry LIKE CONCAT('%', sqlc.arg (search), '%')
        )
        OR (
            sqlc.arg (isPos) = True
            AND pos LIKE CONCAT('%', sqlc.arg (search), '%')
        )
        OR (
            sqlc.arg (isGloss) = True
            AND gloss LIKE CONCAT('%', sqlc.arg (search), '%')
        )
        OR (
            sqlc.arg (isNotes) = True
            AND notes LIKE CONCAT('%', sqlc.arg (search), '%')
        )
    )
ORDER BY
    CASE sqlc.arg (sort)
        WHEN 'entry' THEN entry
        WHEN 'pos' THEN pos
        WHEN 'gloss' THEN gloss
        WHEN 'notes' THEN notes
        ELSE NULL
    END,
    id
LIMIT ?
OFFSET
    ?;

-- name: ReadKalanSearchCount :one
SELECT COUNT(*)
FROM kalan
WHERE is_approved
    AND (
        (
            sqlc.arg (isEntry) = True
            AND entry LIKE CONCAT('%', sqlc.arg (search), '%')
        )
        OR (
            sqlc.arg (isPos) = True
            AND pos LIKE CONCAT('%', sqlc.arg (search), '%')
        )
        OR (
            sqlc.arg (isGloss) = True
            AND gloss LIKE CONCAT('%', sqlc.arg (search), '%')
        )
        OR (
            sqlc.arg (isNotes) = True
            AND notes LIKE CONCAT('%', sqlc.arg (search), '%')
        )
    );

-- name: ReadKalanCount :one
SELECT COUNT(*) FROM kalan WHERE is_approved;

-- name: UpdateKalan :execresult
UPDATE kalan
SET
    entry = ?,
    pos = ?,
    gloss = ?,
    notes = ?
WHERE
    id = ?
    AND is_approved;

-- name: DeleteKalan :execresult
DELETE FROM kalan WHERE id = ? AND is_approved;
