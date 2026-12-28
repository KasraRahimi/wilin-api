-- name: Create :execresult
INSERT INTO recoveries (id, user_id, expired_at) VALUES (?, ?, ?);

-- name: ReadByID :one
SELECT * FROM recoveries WHERE id = ? LIMIT 1;

-- name: ReadActive :many
SELECT recoveries.id, recoveries.expired_at, users.username, users.email
FROM recoveries
JOIN users ON users.id = recoveries.user_id
WHERE recoveries.expired_at > sqlc.arg(now)
ORDER BY recoveries.expired_at;

-- name: DeleteByID :execresult
DELETE FROM recoveries WHERE id = ?;

-- name: DeleteByUserID :execresult
DELETE FROM recoveries WHERE user_id = ?;

-- name: DeleteExpired :execresult
DELETE FROM recoveries WHERE expired_at <= sqlc.arg(now);
