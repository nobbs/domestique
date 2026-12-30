DELETE FROM schema_migrations WHERE version = 68;

-- A rebuild rather than ALTER TABLE ... DROP COLUMN, for the reason
-- migration 041's down migration gives.
CREATE TABLE runtime_settings_pre_features (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  allow_empty_source_deletion INTEGER NOT NULL CHECK (allow_empty_source_deletion IN (0, 1)),
  stale_after_seconds INTEGER NOT NULL CHECK (stale_after_seconds > 0),
  notifications_enabled INTEGER NOT NULL CHECK (notifications_enabled IN (0, 1)),
  success_policy TEXT NOT NULL CHECK (success_policy IN ('every', 'quiet', 'digest')),
  digest_interval_seconds INTEGER NOT NULL CHECK (digest_interval_seconds > 0),
  pushover_base_url TEXT NOT NULL,
  surface_rebuild_interval_seconds INTEGER NOT NULL CHECK (surface_rebuild_interval_seconds > 0),
  updated_at_unix INTEGER NOT NULL,
  wahoo_api_base_url TEXT NOT NULL DEFAULT '',
  wahoo_oauth_base_url TEXT NOT NULL DEFAULT '',
  wahoo_client_id TEXT NOT NULL DEFAULT '',
  ridemodel_coefficients_file TEXT NOT NULL DEFAULT '',
  sync_initial_delay_seconds INTEGER NOT NULL DEFAULT 60,
  timezone TEXT NOT NULL DEFAULT 'Europe/Berlin'
);
INSERT INTO runtime_settings_pre_features (id, allow_empty_source_deletion, stale_after_seconds, notifications_enabled, success_policy,
  digest_interval_seconds, pushover_base_url, surface_rebuild_interval_seconds, updated_at_unix,
  wahoo_api_base_url, wahoo_oauth_base_url, wahoo_client_id, ridemodel_coefficients_file,
  sync_initial_delay_seconds, timezone)
SELECT id, allow_empty_source_deletion, stale_after_seconds, notifications_enabled, success_policy,
  digest_interval_seconds, pushover_base_url, surface_rebuild_interval_seconds, updated_at_unix,
  wahoo_api_base_url, wahoo_oauth_base_url, wahoo_client_id, ridemodel_coefficients_file,
  sync_initial_delay_seconds, timezone
FROM runtime_settings;
DROP TABLE runtime_settings;
ALTER TABLE runtime_settings_pre_features RENAME TO runtime_settings;
