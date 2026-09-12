-- Add the voyeurcus vanity kind (restricted to one specific member, enforced
-- at the application layer, not here). SQLite can't alter a CHECK constraint
-- in place, so the table is rebuilt; nothing references vanity_claims by
-- foreign key, so this is safe to do without touching any other table.
CREATE TABLE vanity_claims_new (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 guild_id TEXT NOT NULL,
 giver_id TEXT NOT NULL,
 recipient_id TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('carry','leader','streamer','toxic','voyeurcus')),
 request_key TEXT NOT NULL UNIQUE,
 claimed_at TEXT NOT NULL,
 daily_window TEXT NOT NULL,
 weekly_window TEXT NOT NULL,
 CHECK(giver_id <> recipient_id)
);
INSERT INTO vanity_claims_new (id,guild_id,giver_id,recipient_id,kind,request_key,claimed_at,daily_window,weekly_window)
 SELECT id,guild_id,giver_id,recipient_id,kind,request_key,claimed_at,daily_window,weekly_window FROM vanity_claims;
DROP TABLE vanity_claims;
ALTER TABLE vanity_claims_new RENAME TO vanity_claims;
CREATE INDEX vanity_daily ON vanity_claims(guild_id,giver_id,kind,daily_window);
CREATE INDEX vanity_weekly ON vanity_claims(guild_id,giver_id,kind,weekly_window);
