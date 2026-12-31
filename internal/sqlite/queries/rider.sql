-- name: GetRiderProfile :one
SELECT max_heart_rate_bpm, resting_heart_rate_bpm, threshold_heart_rate_bpm,
  functional_threshold_power_watts, rider_mass_kg, bike_mass_kg,
  drag_area_m2, rolling_resistance
FROM rider_profiles
WHERE subject = ?;

-- name: UpsertRiderProfile :exec
INSERT INTO rider_profiles (
  subject, max_heart_rate_bpm, resting_heart_rate_bpm, threshold_heart_rate_bpm,
  functional_threshold_power_watts, rider_mass_kg, bike_mass_kg,
  drag_area_m2, rolling_resistance, updated_at_unix
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(subject) DO UPDATE SET
  max_heart_rate_bpm = excluded.max_heart_rate_bpm,
  resting_heart_rate_bpm = excluded.resting_heart_rate_bpm,
  threshold_heart_rate_bpm = excluded.threshold_heart_rate_bpm,
  functional_threshold_power_watts = excluded.functional_threshold_power_watts,
  rider_mass_kg = excluded.rider_mass_kg,
  bike_mass_kg = excluded.bike_mass_kg,
  drag_area_m2 = excluded.drag_area_m2,
  rolling_resistance = excluded.rolling_resistance,
  updated_at_unix = excluded.updated_at_unix;

-- name: ListActivityEffortSamples :many
SELECT recorded_at_unix, heart_rate_bpm, power_watts
FROM activity_records
WHERE target_slot = sqlc.arg(target_slot) AND workout_id = sqlc.arg(workout_id)
  AND (heart_rate_bpm IS NOT NULL OR power_watts IS NOT NULL)
ORDER BY record_index;

-- name: UpsertActivityBestEfforts :exec
INSERT INTO activity_best_efforts (
  target_slot, workout_id, efforts_version, max_heart_rate_bpm, threshold_heart_rate_bpm, threshold_power_watts
) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(target_slot, workout_id) DO UPDATE SET efforts_version = excluded.efforts_version,
  max_heart_rate_bpm = excluded.max_heart_rate_bpm,
  threshold_heart_rate_bpm = excluded.threshold_heart_rate_bpm,
  threshold_power_watts = excluded.threshold_power_watts;

-- Rides whose samples are stored but whose best efforts are not, or not by the
-- current method.
-- name: ListActivitiesAwaitingBestEfforts :many
SELECT a.target_slot, a.workout_id
FROM activities AS a
LEFT JOIN activity_best_efforts AS e ON e.target_slot = a.target_slot AND e.workout_id = a.workout_id
-- The scalars bound before the slice, as ListActivityRides does: sqlc numbers a
-- parameter that follows an expanded slice by its source position, which is no
-- longer the position it binds at.
WHERE a.started_at_unix >= sqlc.arg(since_unix)
  AND (e.efforts_version IS NULL OR e.efforts_version <> sqlc.arg(efforts_version))
  AND a.target_slot IN (sqlc.slice(target_slots))
  AND EXISTS (SELECT 1 FROM activity_records AS r
              WHERE r.target_slot = a.target_slot AND r.workout_id = a.workout_id);

-- name: ListActivityBestEfforts :many
SELECT a.started_at_unix, e.max_heart_rate_bpm, e.threshold_heart_rate_bpm, e.threshold_power_watts
FROM activity_best_efforts AS e
JOIN activities AS a ON a.target_slot = e.target_slot AND a.workout_id = e.workout_id
WHERE a.started_at_unix >= sqlc.arg(since_unix)
  AND e.target_slot IN (sqlc.slice(target_slots))
ORDER BY e.target_slot, e.workout_id;

-- name: ListRiderCredentials :many
SELECT name, value FROM rider_credentials WHERE subject = ?;

-- name: UpsertRiderCredential :exec
INSERT INTO rider_credentials (subject, name, value, updated_at_unix)
VALUES (?, ?, ?, ?)
ON CONFLICT(subject, name) DO UPDATE SET value = excluded.value,
  updated_at_unix = excluded.updated_at_unix;

-- name: DeleteRiderCredential :exec
DELETE FROM rider_credentials WHERE subject = ? AND name = ?;

-- name: ListRiderStoppingRides :many
SELECT moving_seconds, elapsed_seconds, distance_metres
FROM activities
-- The scalar bound before the slices, as ListActivityBestEfforts does.
WHERE started_at_unix >= sqlc.arg(since_unix)
  AND target_slot IN (sqlc.slice(target_slots))
  AND workout_type_id IN (sqlc.slice(workout_type_ids));

-- name: UpsertRiderZwiftFTP :exec
-- Only while both Zwift credentials are held: a poll still in flight when the
-- rider removed them must not write the figure back.
INSERT INTO rider_zwift_profiles (subject, ftp_watts, read_at_unix)
SELECT sqlc.arg(subject), sqlc.arg(ftp_watts), sqlc.arg(read_at_unix)
WHERE (SELECT COUNT(*) FROM rider_credentials
       WHERE subject = sqlc.arg(subject) AND name IN ('zwift.email', 'zwift.password')) = 2
ON CONFLICT(subject) DO UPDATE SET ftp_watts = excluded.ftp_watts,
  read_at_unix = excluded.read_at_unix;

-- name: GetRiderZwiftFTP :one
SELECT ftp_watts, read_at_unix FROM rider_zwift_profiles WHERE subject = ?;

-- name: DeleteRiderZwiftFTP :exec
DELETE FROM rider_zwift_profiles WHERE subject = ?;
