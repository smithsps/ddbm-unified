ALTER TABLE voice_settings ADD COLUMN hub_channel_id TEXT NOT NULL DEFAULT '';
ALTER TABLE voice_settings ADD COLUMN champion_names INTEGER NOT NULL DEFAULT 1 CHECK(champion_names IN (0,1));
