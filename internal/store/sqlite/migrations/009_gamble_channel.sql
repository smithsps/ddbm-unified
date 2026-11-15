CREATE TABLE market_rollups (
 guild_id TEXT NOT NULL, day TEXT NOT NULL, part INTEGER NOT NULL,
 channel_id TEXT NOT NULL, message_id TEXT, nonce TEXT NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1, applied_revision INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'pending', last_error TEXT NOT NULL DEFAULT '',
 attempt INTEGER NOT NULL DEFAULT 0, next_retry_at TEXT, updated_at TEXT NOT NULL,
 PRIMARY KEY(guild_id, day, part)
);
CREATE TABLE market_rollup_entries (
 market_id TEXT PRIMARY KEY REFERENCES markets(id),
 guild_id TEXT NOT NULL, day TEXT NOT NULL, part INTEGER NOT NULL, position INTEGER NOT NULL,
 text TEXT NOT NULL, staked INTEGER NOT NULL DEFAULT 0,
 folded_revision INTEGER NOT NULL, board_removed INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL
);
CREATE TABLE market_pings (
 channel_id TEXT NOT NULL, message_id TEXT NOT NULL, market_id TEXT NOT NULL REFERENCES markets(id),
 created_at TEXT NOT NULL, PRIMARY KEY(channel_id, message_id)
);
-- Historical boards stay in place rather than flooding the first day's rollup.
UPDATE discord_market_messages SET status='folded'
 WHERE market_id IN (SELECT id FROM markets WHERE state IN ('resolved','canceled'));

CREATE TABLE next_game_markets (
 market_id TEXT PRIMARY KEY REFERENCES markets(id),
 guild_id TEXT NOT NULL, subject_user_id TEXT NOT NULL, subject_puuid TEXT NOT NULL,
 subject_name TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('waiting','bound','expired','canceled')),
 expires_at TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX next_game_one_waiting ON next_game_markets(guild_id, subject_user_id) WHERE state='waiting';
