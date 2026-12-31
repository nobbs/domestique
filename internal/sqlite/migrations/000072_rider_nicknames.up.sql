-- The nickname a rider last signed in with, kept past the session row that
-- brought it: sessions are pruned a day later, and an admin still reads a list
-- of owners. A display label, personal data of the same kind as the subject.
CREATE TABLE rider_nicknames (
  subject TEXT PRIMARY KEY,
  nickname TEXT NOT NULL
);
INSERT INTO rider_nicknames (subject, nickname)
SELECT subject, nickname FROM web_sessions
WHERE nickname IS NOT NULL AND nickname != ''
ORDER BY created_at_unix, rowid
ON CONFLICT (subject) DO UPDATE SET nickname = excluded.nickname;
INSERT INTO schema_migrations (version, applied_at_unix) VALUES (72, CAST(strftime('%s', 'now') AS INTEGER));
