-- A bearer credential an admin mints for a program. Only the digest of the
-- token is stored. AUTOINCREMENT so a revoked token's id, which the logs name
-- it by, is never handed to a later one. A null expiry never expires.
CREATE TABLE api_tokens (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  token_digest      BLOB    NOT NULL UNIQUE,
  subject           TEXT    NOT NULL,
  display           TEXT    NOT NULL,
  name              TEXT    NOT NULL,
  writable          INTEGER NOT NULL CHECK (writable IN (0, 1)),
  created_at_unix   INTEGER NOT NULL,
  expires_at_unix   INTEGER,
  last_used_at_unix INTEGER
);
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (69, CAST(strftime('%s', 'now') AS INTEGER));
