-- What each ride's own best efforts imply for its rider's numbers, so the
-- suggestions are a fold over stored figures rather than a rescan of every
-- sample. Apart from activity_metrics, which only a rider with a profile has.
--
-- Nullable: a ride without a sensor, or too short for a window, holds none. A
-- ride recorded before this table has no row until the suggestions first need it.
CREATE TABLE activity_best_efforts (
  target_slot              TEXT    NOT NULL,
  workout_id               INTEGER NOT NULL,
  efforts_version          INTEGER NOT NULL,
  max_heart_rate_bpm       REAL,
  threshold_heart_rate_bpm REAL,
  threshold_power_watts    REAL,
  PRIMARY KEY (target_slot, workout_id),
  FOREIGN KEY (target_slot, workout_id) REFERENCES activities(target_slot, workout_id) ON DELETE CASCADE
);
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (73, CAST(strftime('%s', 'now') AS INTEGER));
