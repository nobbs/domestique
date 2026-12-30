-- Which areas of the service an operator has switched off. Off hides pages and
-- stops tasks; no stored row is removed.
ALTER TABLE runtime_settings ADD COLUMN planner_off INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runtime_settings ADD COLUMN rides_off INTEGER NOT NULL DEFAULT 0;
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (68, CAST(strftime('%s', 'now') AS INTEGER));
