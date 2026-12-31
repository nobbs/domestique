package sqlite

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 061's down drops the plans table outright; a rollback must not leave a
// stored plan behind for a re-migration to collide with.
func TestMigration061DownDropsPlans(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "plans-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(61))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO plans (id, name, profile, waypoints, coordinates, distance_metres, ascent_metres,
			published, version, created_at_unix_nano, updated_at_unix_nano)
		VALUES (123456789, 'Sunday loop', 'gravel', '[[8.4,49.0],[8.5,49.1]]', x'5b5d',
			1000, 50, 0, 1, 1700000000000000000, 1700000000000000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(60))

	var tableCount int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='plans'`).Scan(&tableCount))
	assert.Zero(t, tableCount, "plans table must be gone after rollback")

	require.NoError(t, migration.Migrate(61), "must be able to re-migrate up after rolling back")
}

func TestMigration062DownKeepsEveryPlan(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "plan-pushing-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(62))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO plans (id, name, profile, waypoints, coordinates, distance_metres, ascent_metres,
			published, version, created_at_unix_nano, updated_at_unix_nano, pushing)
		VALUES (123456789, 'Sunday loop', 'gravel', '[[8.4,49.0],[8.5,49.1]]', x'5b5d',
			1000, 50, 1, 3, 1700000000000000000, 1700000000000000001, '[[100,200]]')`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(61))

	var name string
	var version int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT name, version FROM plans WHERE id = 123456789`).Scan(&name, &version))
	assert.Equal(t, "Sunday loop", name)
	assert.Equal(t, 3, version)
	var pushingColumns int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('plans') WHERE name = 'pushing'`).Scan(&pushingColumns))
	assert.Zero(t, pushingColumns, "the pushing column must be gone after rollback")

	require.NoError(t, migration.Migrate(62), "must be able to re-migrate up after rolling back")
}

func TestMigration063DownKeepsEveryPlan(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "plan-cues-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(63))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO plans (id, name, profile, waypoints, coordinates, distance_metres, ascent_metres,
			published, version, created_at_unix_nano, updated_at_unix_nano, pushing, turns, cues)
		VALUES (123456789, 'Sunday loop', 'gravel', '[[8.4,49.0],[8.5,49.1]]', x'5b5d',
			1000, 50, 1, 3, 1700000000000000000, 1700000000000000001, '[[100,200]]',
			'[{"turn":"left","metres":10}]', 1)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(62))

	var name, pushing string
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT name, pushing FROM plans WHERE id = 123456789`).Scan(&name, &pushing))
	assert.Equal(t, "Sunday loop", name)
	assert.Equal(t, "[[100,200]]", pushing, "the walking windows survive the rollback")
	var cueColumns int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('plans') WHERE name IN ('turns', 'cues')`).Scan(&cueColumns))
	assert.Zero(t, cueColumns, "the cue columns must be gone after rollback")

	require.NoError(t, migration.Migrate(63), "must be able to re-migrate up after rolling back")
}

func TestMigration064DownKeepsEveryPlan(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "plan-avoid-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(64))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO plans (id, name, profile, waypoints, coordinates, distance_metres, ascent_metres,
			published, version, created_at_unix_nano, updated_at_unix_nano, pushing, turns, cues, straight, avoid)
		VALUES (123456789, 'Sunday loop', 'gravel', '[[8.4,49.0],[8.5,49.1]]', x'5b5d',
			1000, 50, 1, 3, 1700000000000000000, 1700000000000000001, '[]',
			'[{"turn":"left","metres":10}]', 1, '[1]', '[[8.45,49.05,250]]')`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(63))

	var turns string
	var cues int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT turns, cues FROM plans WHERE id = 123456789`).Scan(&turns, &cues))
	assert.JSONEq(t, `[{"turn":"left","metres":10}]`, turns, "the turns survive the rollback")
	assert.Equal(t, 1, cues, "the cue switch survives the rollback")
	var gone int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('plans') WHERE name IN ('straight', 'avoid')`).Scan(&gone))
	assert.Zero(t, gone, "the new columns must be gone after rollback")

	require.NoError(t, migration.Migrate(64), "must be able to re-migrate up after rolling back")
}

func TestMigration068DownKeepsTheOtherSettings(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "features-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()
	require.NoError(t, migration.Migrate(68))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)
	_, err = database.ExecContext(t.Context(),
		`UPDATE runtime_settings SET rides_off = 1, timezone = 'Europe/Lisbon', wahoo_client_id = 'client-id'`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(67))

	var timezone, clientID string
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT timezone, wahoo_client_id FROM runtime_settings WHERE id = 1`).Scan(&timezone, &clientID))
	assert.Equal(t, "Europe/Lisbon", timezone)
	assert.Equal(t, "client-id", clientID)
	var gone int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('runtime_settings') WHERE name IN ('planner_off', 'rides_off')`).Scan(&gone))
	assert.Zero(t, gone, "the switches must be gone after rollback")

	require.NoError(t, migration.Migrate(68), "must be able to re-migrate up after rolling back")
}

func TestMigration065DownKeepsEverySource(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "source-sync-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(65))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO runtime_source (position, provider, base_url, sync_to_wahoo)
		VALUES (0, 'komoot', 'https://api.komoot.de', 0)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(64))

	var provider, baseURL string
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT provider, base_url FROM runtime_source WHERE position = 0`).Scan(&provider, &baseURL))
	assert.Equal(t, "komoot", provider)
	assert.Equal(t, "https://api.komoot.de", baseURL)
	var gone int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('runtime_source') WHERE name = 'sync_to_wahoo'`).Scan(&gone))
	assert.Zero(t, gone, "the switch must be gone after rollback")

	require.NoError(t, migration.Migrate(65), "must be able to re-migrate up after rolling back")
}

// No down migration in this repo is otherwise exercised by anything: the
// compatibility harness only ever migrates forward. 029's down is the one
// that rebuilds a table rather than dropping it outright, so it is the one
// most worth actually running — a mistake in the rebuild loses every session
// row, silently, on whatever operator ever needs it.
func TestMigration029DownRebuildsWebSessions(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "web-sessions-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(29))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `INSERT INTO web_sessions (token_digest, subject, display, admin, created_at_unix, renewed_at_unix, expires_at_unix) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		loginDigest(99), "github|123", "Rider", 1, 1700000000, 1700000000, 1700086400)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(28))

	var subject, display string
	var created, renewed, expires int64
	err = database.QueryRowContext(t.Context(), `SELECT subject, display, created_at_unix, renewed_at_unix, expires_at_unix FROM web_sessions`).
		Scan(&subject, &display, &created, &renewed, &expires)
	require.NoError(t, err, "row must survive the rollback")
	require.Equal(t, "github|123", subject)
	require.Equal(t, "Rider", display)
	require.EqualValues(t, 1700086400, expires)

	var adminColumnCount int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pragma_table_info('web_sessions') WHERE name='admin'`).Scan(&adminColumnCount))
	require.Zero(t, adminColumnCount, "admin column must be gone after rollback")

	var indexCount int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='web_sessions_expiry_index'`).Scan(&indexCount))
	require.Equal(t, 1, indexCount, "the expiry index must survive the rebuild")

	require.NoError(t, migration.Migrate(29), "must be able to re-migrate up after rolling back")
}

// 030's down uses ALTER TABLE ... DROP COLUMN rather than 029's rebuild
// pattern — targets is referenced by foreign key from oauth_transactions and
// target_stages, and a rebuild's DROP TABLE fails against any row those
// still reference. Exercised with exactly such a referencing row present, so
// a regression here would be the FK violation a rebuild would hit for real.
func TestMigration030DownDropsOwnerSubjectWithReferencingRowsPresent(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "target-ownership-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(30))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, owner_subject, authorization_state, updated_at_unix) VALUES (?, ?, ?, ?)`,
		"github|123", "github|123", "authorized", 1700000000)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(),
		`INSERT INTO oauth_transactions (id, target_slot, state_digest, code_verifier, expires_at_unix, caller_login) VALUES (?, ?, ?, ?, ?, ?)`,
		"tx-1", "github|123", loginDigest(1), "verifier", 1700086400, "github|123")
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(29), "must roll back cleanly despite the referencing oauth_transactions row")

	var slot, state string
	err = database.QueryRowContext(t.Context(), `SELECT slot, authorization_state FROM targets`).Scan(&slot, &state)
	require.NoError(t, err, "the target row must survive the rollback")
	require.Equal(t, "github|123", slot)
	require.Equal(t, "authorized", state)

	var referencingRows int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM oauth_transactions WHERE target_slot = ?`, "github|123").Scan(&referencingRows))
	require.Equal(t, 1, referencingRows, "the referencing row must survive the rollback")

	var ownerColumnCount int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pragma_table_info('targets') WHERE name='owner_subject'`).Scan(&ownerColumnCount))
	require.Zero(t, ownerColumnCount, "owner_subject column must be gone after rollback")

	require.NoError(t, migration.Migrate(30), "must be able to re-migrate up after rolling back")
}

// 031's down drops two tables that reference targets; the referenced target
// row and everything else must be untouched, and the schema must come back.
func TestMigration031DownDropsActivityTablesOnly(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "activities-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(31))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(30))

	var targets, tables int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM targets`).Scan(&targets))
	require.Equal(t, 1, targets, "the target row must survive the rollback")
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('activities', 'activity_records')`).Scan(&tables))
	require.Zero(t, tables, "both activity tables must be gone")

	require.NoError(t, migration.Migrate(31), "must be able to re-migrate up after rolling back")
}

// 032's down drops the skip table alone; the activities beside it stay.
func TestMigration032DownDropsActivitySkipsOnly(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "activity-skips-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(32))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(),
		`INSERT INTO activity_skips (target_slot, workout_id, attempts, last_attempt_unix, observed) VALUES ('rider-a', 2, 1, 1700000000, 'HTTP 404')`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(31))

	var activities, tables int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activities`).Scan(&activities))
	require.Equal(t, 1, activities, "the activity row must survive the rollback")
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name = 'activity_skips'`).Scan(&tables))
	require.Zero(t, tables, "the skip table must be gone")

	require.NoError(t, migration.Migrate(32), "must be able to re-migrate up after rolling back")
}

// 033's down drops two columns from a table activity_records references, which
// is why it drops columns rather than rebuilding; exercised with such a record
// present so a regression is the foreign key failure a rebuild would hit.
func TestMigration033DownDropsRecordStateColumnsOnly(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "records-state-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(33))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix, records_state)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000, 'stored')`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(),
		`INSERT INTO activity_records (target_slot, workout_id, record_index, recorded_at_unix, power_watts)
		 VALUES ('rider-a', 1, 0, 1700000001, 240)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(32), "must roll back cleanly despite the referencing record row")

	var records int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activity_records`).Scan(&records))
	require.Equal(t, 1, records, "the sample row must survive the rollback")

	var columns int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('activities') WHERE name IN ('records_state', 'fit_checksum_failed')`).Scan(&columns))
	require.Zero(t, columns, "both columns must be gone after rollback")

	require.NoError(t, migration.Migrate(33), "must be able to re-migrate up after rolling back")
}

// 034's down drops the singleton coefficient row's table and nothing else.
func TestMigration034DownDropsTheCoefficientTableOnly(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "ridemodel-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(34))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO ridemodel_coefficients (id, seconds_per_km, seconds_per_ascent_m, updated_at_unix)
		VALUES (1, 145.3578, 3.2190, 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO ridemodel_coefficients (id, seconds_per_km, seconds_per_ascent_m, updated_at_unix)
		VALUES (2, 1, 1, 1700000000)`)
	require.Error(t, err, "the table holds one row: a second id must be refused")

	require.NoError(t, migration.Migrate(33))

	var tables int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='ridemodel_coefficients'`).Scan(&tables))
	require.Zero(t, tables, "the coefficient table must be gone")
	var settings int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM runtime_settings`).Scan(&settings))
	require.Equal(t, 1, settings, "the settings row must survive the rollback")

	require.NoError(t, migration.Migrate(34), "must be able to re-migrate up after rolling back")
}

// 036 is the one data migration in this history: it deletes rows rather than
// changing a table, so what it removes and what it spares are both worth
// proving. Its down cannot restore them, which is exactly why the up must not
// reach further than the workouts a poll would now refuse.
func TestMigration036RemovesOnlyNonCyclingActivities(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "cycling-only.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(35))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	// 15 road, 61 indoor trainer and 64 e-bike are cycling; 1 and 3 are not.
	for _, workoutType := range []int{15, 61, 64, 1, 3} {
		_, err = database.ExecContext(t.Context(), `
			INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
				distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
			VALUES ('rider-a', ?, ?, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000)`, workoutType, workoutType)
		require.NoError(t, err)
		_, err = database.ExecContext(t.Context(), `
			INSERT INTO activity_records (target_slot, workout_id, record_index, recorded_at_unix)
			VALUES ('rider-a', ?, 0, 1700000000)`, workoutType)
		require.NoError(t, err)
	}

	require.NoError(t, migration.Migrate(36))

	var kept []int
	rows, err := database.QueryContext(t.Context(), `SELECT workout_type_id FROM activities ORDER BY workout_type_id`)
	require.NoError(t, err)
	defer closeRows(rows)
	for rows.Next() {
		var workoutType int
		require.NoError(t, rows.Scan(&workoutType))
		kept = append(kept, workoutType)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []int{15, 61, 64}, kept, "every biking type stays, including indoor and e-bike")

	var records int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM activity_records`).Scan(&records))
	require.Equal(t, 3, records, "a deleted activity takes its records with it, and no others")

	var targets int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM targets`).Scan(&targets))
	require.Equal(t, 1, targets, "the target row is untouched")

	require.NoError(t, migration.Migrate(35), "the down migration must apply")
	require.NoError(t, migration.Migrate(36), "must be able to re-migrate up after rolling back")
}

// 056's down rebuilds rider_profiles without the bicycle pair; the six
// earlier fields must survive the rebuild untouched.
func TestMigration056DownKeepsAStoredProfilesEarlierFields(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "rider-bicycle-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(56))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(), `
		INSERT INTO rider_profiles (subject, max_heart_rate_bpm, resting_heart_rate_bpm, threshold_heart_rate_bpm,
			functional_threshold_power_watts, rider_mass_kg, bike_mass_kg, drag_area_m2, rolling_resistance, updated_at_unix)
		VALUES ('rider-a', 190, 50, 165, 280, 70, 9, 0.3, 0.005, 1700000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(55))

	var maximum, resting, threshold, ftp, riderMass, bikeMass float64
	err = database.QueryRowContext(t.Context(),
		`SELECT max_heart_rate_bpm, resting_heart_rate_bpm, threshold_heart_rate_bpm,
			functional_threshold_power_watts, rider_mass_kg, bike_mass_kg FROM rider_profiles WHERE subject = 'rider-a'`).
		Scan(&maximum, &resting, &threshold, &ftp, &riderMass, &bikeMass)
	require.NoError(t, err, "the profile row must survive the rollback")
	require.InDelta(t, 190.0, maximum, 0)
	require.InDelta(t, 50.0, resting, 0)
	require.InDelta(t, 165.0, threshold, 0)
	require.InDelta(t, 280.0, ftp, 0)
	require.InDelta(t, 70.0, riderMass, 0)
	require.InDelta(t, 9.0, bikeMass, 0)

	var bicycleColumns int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('rider_profiles') WHERE name IN ('drag_area_m2', 'rolling_resistance')`).
		Scan(&bicycleColumns))
	require.Zero(t, bicycleColumns, "the bicycle columns must be gone after rollback")

	require.NoError(t, migration.Migrate(56), "must be able to re-migrate up after rolling back")
}

// 057's down rebuilds activity_metrics without the pedalling-share columns;
// a populated row's other columns, including the legacy estimate_* ones,
// must survive.
func TestMigration057DownKeepsAPopulatedMetricsRow(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "estimate-pedalling-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(57))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activity_metrics (target_slot, workout_id, estimated_power_watts, estimate_autocorrelation,
			estimated_pedalling_share, input_drag_area, input_rolling_resistance,
			input_max_heart_rate, input_resting_heart_rate, input_threshold_heart_rate, input_threshold_power,
			computed_at_unix)
		VALUES ('rider-a', 1, 210, 0.4, 0.9, 0.3, 0.005, 190, 50, 165, 280, 1700000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(56))

	var estimatedPower, autocorrelation float64
	err = database.QueryRowContext(t.Context(),
		`SELECT estimated_power_watts, estimate_autocorrelation FROM activity_metrics WHERE target_slot = 'rider-a' AND workout_id = 1`).
		Scan(&estimatedPower, &autocorrelation)
	require.NoError(t, err, "the metrics row must survive the rollback")
	require.InDelta(t, 210.0, estimatedPower, 0)
	require.InDelta(t, 0.4, autocorrelation, 0, "the legacy estimate_* column must survive the rollback")

	var pedallingShareColumns int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('activity_metrics') WHERE name IN ('estimated_pedalling_share', 'input_drag_area', 'input_rolling_resistance')`).
		Scan(&pedallingShareColumns))
	require.Zero(t, pedallingShareColumns, "the pedalling-share columns must be gone after rollback")

	require.NoError(t, migration.Migrate(57), "must be able to re-migrate up after rolling back")
}

// 058's down rebuilds activity_metrics without the two coverage columns; a
// populated row's other columns, including the pedalling-share ones 057
// added, must survive.
func TestMigration058DownKeepsAPopulatedMetricsRow(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "series-coverage-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(58))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activity_metrics (target_slot, workout_id, estimated_power_watts, estimated_pedalling_share,
			heart_rate_coverage, power_coverage, input_drag_area, input_rolling_resistance,
			input_max_heart_rate, input_resting_heart_rate, input_threshold_heart_rate, input_threshold_power,
			computed_at_unix)
		VALUES ('rider-a', 1, 210, 0.9, 0.97, 0.94, 0.3, 0.005, 190, 50, 165, 280, 1700000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(57))

	var estimatedPower, pedallingShare float64
	err = database.QueryRowContext(t.Context(),
		`SELECT estimated_power_watts, estimated_pedalling_share FROM activity_metrics WHERE target_slot = 'rider-a' AND workout_id = 1`).
		Scan(&estimatedPower, &pedallingShare)
	require.NoError(t, err, "the metrics row must survive the rollback")
	require.InDelta(t, 210.0, estimatedPower, 0)
	require.InDelta(t, 0.9, pedallingShare, 0, "057's own column must survive 058's rollback")

	var coverageColumns int
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM pragma_table_info('activity_metrics') WHERE name IN ('heart_rate_coverage', 'power_coverage')`).
		Scan(&coverageColumns))
	require.Zero(t, coverageColumns, "the coverage columns must be gone after rollback")

	require.NoError(t, migration.Migrate(58), "must be able to re-migrate up after rolling back")
}

// 059's down drops the analysis tables alone; the ride they describe stays.
func TestMigration059DownDropsTheAnalysisTablesOnly(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "analyses-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(59))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activity_analyses (target_slot, workout_id, text, model, prompt_revision, analysed_at_unix)
		VALUES ('rider-a', 1, 'said', 'model', 1, 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `INSERT INTO analysis_state (id, enabled_since_unix) VALUES (1, 1700000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(58))

	var activities, tables int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activities`).Scan(&activities))
	require.Equal(t, 1, activities, "the ride must survive the rollback")
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('activity_analyses', 'analysis_state')`).Scan(&tables))
	require.Zero(t, tables, "both analysis tables must be gone")

	require.NoError(t, migration.Migrate(59), "must be able to re-migrate up after rolling back")
}

// 060 owes every matched ride a fresh pass, leaving a ride that matched nothing
// settled; its down keeps both matches.
func TestMigration060ReowesMatchedRidesAndItsDownKeepsTheMatches(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "route-clock-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(59))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	_, err = database.ExecContext(t.Context(),
		`INSERT INTO targets (slot, authorization_state, updated_at_unix) VALUES ('rider-a', 'authorized', 1700000000)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activities (target_slot, workout_id, workout_type_id, workout_type_location_id, started_at_unix,
			distance_metres, moving_seconds, elapsed_seconds, ascent_metres, raw_summary_json, updated_at_unix)
		VALUES ('rider-a', 1, 15, 1, 1700000000, 1000, 60, 65, 10, '{}', 1700000000),
		       ('rider-a', 2, 15, 1, 1700000100, 1000, 60, 65, 10, '{}', 1700000100)`)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `
		INSERT INTO activity_route_match (target_slot, workout_id, provider, route_id, stage_order,
			route_coverage, ride_coverage, direction, library_hash, matched_at_unix)
		VALUES ('rider-a', 1, 'veloplanner', 7, 1, 0.95, 0.96, 'forward', 'library', 1700000000),
		       ('rider-a', 2, NULL, NULL, NULL, NULL, NULL, NULL, 'library', 1700000000)`)
	require.NoError(t, err)

	require.NoError(t, migration.Migrate(60))

	var matched, unmatched string
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT library_hash FROM activity_route_match WHERE workout_id = 1`).Scan(&matched))
	require.NoError(t, database.QueryRowContext(t.Context(),
		`SELECT library_hash FROM activity_route_match WHERE workout_id = 2`).Scan(&unmatched))
	assert.Empty(t, matched, "the matched ride is owed a fresh pass")
	assert.Equal(t, "library", unmatched, "a ride that matched nothing stays settled")

	require.NoError(t, migration.Migrate(59))

	var matches int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activity_route_match`).Scan(&matches))
	assert.Equal(t, 2, matches, "both matches must survive the rollback")

	require.NoError(t, migration.Migrate(60), "must be able to re-migrate up after rolling back")
}

func TestMigration072SeedsNicknamesAndItsDownKeepsTheSessions(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "web-sessions-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(71))

	database, err := openDatabase(dbPath)
	require.NoError(t, err)
	defer closeDatabase(database)

	for index, session := range []struct {
		nickname any
		subject  string
		created  int64
	}{
		{"Ryan", "rider-a", 1700000100},
		{"Ry", "rider-a", 1700000000},
		{nil, "rider-b", 1700000000},
	} {
		_, err = database.ExecContext(t.Context(), `INSERT INTO web_sessions (token_digest, subject, display, nickname, admin, created_at_unix, renewed_at_unix, expires_at_unix) VALUES (?, ?, 'Rider', ?, 0, ?, ?, 1700086400)`,
			loginDigest(byte(90+index)), session.subject, session.nickname, session.created, session.created)
		require.NoError(t, err)
	}

	require.NoError(t, migration.Migrate(72))
	var subject, nickname string
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT subject, nickname FROM rider_nicknames`).Scan(&subject, &nickname))
	require.Equal(t, "rider-a", subject)
	require.Equal(t, "Ryan", nickname, "the newest session's nickname")

	require.NoError(t, migration.Migrate(71))
	var sessions int
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM web_sessions`).Scan(&sessions))
	require.Equal(t, 3, sessions)
	require.NoError(t, migration.Migrate(72), "must be able to re-migrate up after rolling back")
}

// A rebuild-style down migration recreates its table with the columns in a
// different physical order than the forward migrations produce; the schema
// fingerprint must not treat that as a mismatch, or a database rolled back
// and migrated forward again is refused forever with "state schema differs
// from the current baseline".
func TestValidateSchemaSurvivesARollbackAndReplay(t *testing.T) {
	t.Parallel()
	for _, rollbackTo := range []uint{59, 57, 56, 55, 45} {
		t.Run(strconv.Itoa(int(rollbackTo)), func(t *testing.T) {
			t.Parallel()
			dbPath := filepath.Join(t.TempDir(), "rollback-replay.db")
			migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
			require.NoError(t, err)
			defer closeFn()

			require.NoError(t, migration.Migrate(currentSchemaVersion))
			require.NoError(t, migration.Migrate(rollbackTo))
			require.NoError(t, migration.Migrate(currentSchemaVersion))

			database, err := openDatabase(dbPath)
			require.NoError(t, err)
			defer closeDatabase(database)

			require.NoError(t, validateSchema(t.Context(), database, currentSchemaVersion, migrationFiles, "migrations"))
		})
	}
}
