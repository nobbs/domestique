-- How often an answer about one ride was unusable. Each request is billed, so a
-- ride that keeps drawing such an answer stops being owed one. Keyed to the
-- ride, like its analysis, and removed wherever that is.
CREATE TABLE activity_analysis_attempts (
  target_slot TEXT    NOT NULL,
  workout_id  INTEGER NOT NULL,
  unusable    INTEGER NOT NULL,
  PRIMARY KEY (target_slot, workout_id),
  FOREIGN KEY (target_slot, workout_id) REFERENCES activities(target_slot, workout_id) ON DELETE CASCADE
);
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (74, CAST(strftime('%s', 'now') AS INTEGER));
