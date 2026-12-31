-- What the geocoder called a waypoint's rounded coordinate. An empty name is an
-- answer: open country. Ids only grow, so the smallest are the oldest.
CREATE TABLE place_names (
  id         INTEGER PRIMARY KEY,
  coordinate TEXT NOT NULL UNIQUE,
  name       TEXT NOT NULL
);
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (70, CAST(strftime('%s', 'now') AS INTEGER));
