-- name: Create :execresult
INSERT INTO refresh_tokens (user_id, expired_at) VALUES (?, ?);

-- The user is checked too: restoring a backup makes the database give out the same ids again
-- name: ReadByIDAndUser :one
SELECT * FROM refresh_tokens WHERE id = ? AND user_id = ? LIMIT 1;

-- name: ReadAllActive :many
SELECT refresh_tokens.id, refresh_tokens.expired_at, users.username
FROM refresh_tokens
JOIN users ON users.id = refresh_tokens.user_id
WHERE refresh_tokens.expired_at > sqlc.arg(now)
ORDER BY refresh_tokens.id DESC;

-- name: DeleteByID :execresult
DELETE FROM refresh_tokens WHERE id = ?;

-- name: DeleteByUserID :execresult
DELETE FROM refresh_tokens WHERE user_id = ?;

-- name: DeleteExpired :execresult
DELETE FROM refresh_tokens WHERE expired_at <= sqlc.arg(now);
