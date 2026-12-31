-- name: DeleteExpiredAPITokens :exec
DELETE FROM api_tokens WHERE expires_at_unix <= ?;

-- name: InsertAPIToken :one
INSERT INTO api_tokens (token_digest, subject, display, name, writable, created_at_unix, expires_at_unix)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: GetAPIToken :one
SELECT * FROM api_tokens WHERE token_digest = ? AND (expires_at_unix IS NULL OR expires_at_unix > sqlc.arg(now_unix));

-- name: ListAPITokens :many
SELECT * FROM api_tokens WHERE expires_at_unix IS NULL OR expires_at_unix > sqlc.arg(now_unix) ORDER BY id DESC;

-- name: TouchAPIToken :exec
UPDATE api_tokens SET last_used_at_unix = ? WHERE id = ?;

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE id = ?;
