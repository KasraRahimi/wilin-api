-- Lets kalan hold proposals: words that aren't approved yet.
-- Existing words become approved through the default.

-- +goose Up
ALTER TABLE kalan
    ADD COLUMN is_approved BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN proposed_by INT NULL,
    ADD FOREIGN KEY (proposed_by) REFERENCES users (id) ON DELETE SET NULL;
