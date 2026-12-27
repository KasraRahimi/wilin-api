-- The tables as they were before migrations were introduced.
-- Existing databases already have them, so this changes nothing there.

-- +goose Up
CREATE TABLE IF NOT EXISTS users (
    id INT PRIMARY KEY AUTO_INCREMENT,
    email VARCHAR(127) UNIQUE NOT NULL,
    username VARCHAR(31) UNIQUE NOT NULL,
    password VARCHAR(255) NOT NULL,
    role VARCHAR(255) NOT NULL
);

CREATE TABLE IF NOT EXISTS recoveries (
    id VARCHAR(255) PRIMARY KEY NOT NULL,
    user_id INT NOT NULL,
    expired_at TIMESTAMP NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS proposals (
    id INT PRIMARY KEY AUTO_INCREMENT,
    user_id INT,
    entry VARCHAR(255) NOT NULL,
    pos VARCHAR(255) NOT NULL,
    gloss VARCHAR(255) NOT NULL,
    notes VARCHAR(2047) NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS kalan (
    id INT PRIMARY KEY AUTO_INCREMENT,
    entry VARCHAR(255) NOT NULL,
    pos VARCHAR(255) NOT NULL,
    gloss VARCHAR(255) NOT NULL,
    notes VARCHAR(2047) NOT NULL
);
