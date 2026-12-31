-- The text of the grammar page. Each save adds a row, and the newest row is the page.

-- +goose Up
CREATE TABLE grammar_versions (
    id INT PRIMARY KEY AUTO_INCREMENT,
    content MEDIUMTEXT NOT NULL,
    user_id INT NULL,
    saved_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL
);
