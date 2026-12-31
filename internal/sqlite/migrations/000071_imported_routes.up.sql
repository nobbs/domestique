-- Every source route a stored share has held, kept after it leaves, so that one
-- missing from a single read is not new when it returns.
CREATE TABLE imported_source_routes (
  provider TEXT NOT NULL,
  route_id INTEGER NOT NULL,
  PRIMARY KEY (provider, route_id)
);
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (71, CAST(strftime('%s', 'now') AS INTEGER));
