-- Copies every proposal into kalan, where it gets a new id.
-- Keep this file to a single INSERT: a table change here would end the transaction
-- that stops the rows from being copied twice.
-- The proposals table is no longer used, but stays as a safety copy.

-- +goose Up
INSERT INTO kalan (entry, pos, gloss, notes, is_approved, proposed_by)
SELECT entry, pos, gloss, notes, FALSE, user_id
FROM proposals
ORDER BY id;
