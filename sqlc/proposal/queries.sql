-- A proposal is a row of kalan that isn't approved yet. Every query here must check
-- NOT is_approved. Without it, users could edit or delete their words after approval.

-- name: CreateProposal :execresult
INSERT INTO
    kalan (
        proposed_by,
        entry,
        pos,
        gloss,
        notes,
        is_approved
    )
VALUES (?, ?, ?, ?, ?, FALSE);

-- name: ReadAllProposalsWithUsername :many
SELECT k.id, k.proposed_by, u.username, k.entry, k.pos, k.gloss, k.notes
FROM kalan k
    JOIN users u ON u.id = k.proposed_by
WHERE
    NOT k.is_approved
ORDER BY k.id;

-- name: ReadProposalsByUserIDWithUsername :many
SELECT k.id, k.proposed_by, u.username, k.entry, k.pos, k.gloss, k.notes
FROM kalan k
    JOIN users u ON u.id = k.proposed_by
WHERE
    u.id = ?
    AND NOT k.is_approved
ORDER BY k.id;

-- name: ReadProposalByIDWithUsername :one
SELECT k.id, k.proposed_by, u.username, k.entry, k.pos, k.gloss, k.notes
FROM kalan k
    JOIN users u ON u.id = k.proposed_by
WHERE
    k.id = ?
    AND NOT k.is_approved
LIMIT 1;

-- name: Update :execresult
UPDATE kalan
SET
    entry = ?,
    pos = ?,
    gloss = ?,
    notes = ?
WHERE
    id = ?
    AND NOT is_approved;

-- name: Approve :execresult
-- TRUE is fixed here and never comes from the request, so nothing can turn a word
-- back into a proposal.
UPDATE kalan
SET
    entry = ?,
    pos = ?,
    gloss = ?,
    notes = ?,
    is_approved = TRUE
WHERE
    id = ?
    AND NOT is_approved;

-- name: Delete :execresult
DELETE FROM kalan WHERE id = ? AND NOT is_approved;
