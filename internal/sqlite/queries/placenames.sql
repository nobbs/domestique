-- name: GetPlaceName :one
SELECT name FROM place_names WHERE coordinate = ?;

-- name: UpsertPlaceName :exec
INSERT INTO place_names (coordinate, name) VALUES (?, ?)
ON CONFLICT (coordinate) DO UPDATE SET name = excluded.name;

-- name: PrunePlaceNames :exec
DELETE FROM place_names
WHERE id <= (SELECT MAX(newest.id) FROM place_names AS newest) - CAST(sqlc.arg(kept) AS INTEGER);
