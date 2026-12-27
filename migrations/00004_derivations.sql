-- What each word is made of. One row is one part: talwinilmo <- talwin + '-ilmo'.
-- Always link to the nearest word (talwin, not talwo), so a part never needs two affixes.

-- +goose Up
CREATE TABLE derivations (
    word_id INT NOT NULL,
    source_id INT NOT NULL,
    position TINYINT NOT NULL,
    affix VARCHAR(31) NULL,
    -- Not (word_id, source_id): a word can have the same part twice
    PRIMARY KEY (word_id, position),
    FOREIGN KEY (word_id) REFERENCES kalan (id) ON DELETE CASCADE,
    FOREIGN KEY (source_id) REFERENCES kalan (id) ON DELETE CASCADE
);
