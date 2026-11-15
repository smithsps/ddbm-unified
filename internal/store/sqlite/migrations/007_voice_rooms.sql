CREATE TABLE voice_settings (
 guild_id TEXT PRIMARY KEY,
 category_id TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE TABLE voice_rooms (
 channel_id TEXT PRIMARY KEY,
 guild_id TEXT NOT NULL,
 owner_id TEXT NOT NULL,
 empty_sweeps INTEGER NOT NULL DEFAULT 0 CHECK(empty_sweeps >= 0),
 created_at TEXT NOT NULL,
 UNIQUE(guild_id, owner_id)
);
