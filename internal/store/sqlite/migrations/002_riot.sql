-- League auto-betting. A Riot market is an ordinary market with a side table
-- holding the Riot identifiers and the polling state machine, so settlement
-- reuses exactly the same ledger path as a manual prop market.

CREATE TABLE riot_accounts (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 guild_id TEXT NOT NULL,
 discord_user_id TEXT NOT NULL,
 display_name TEXT NOT NULL DEFAULT '',
 puuid TEXT NOT NULL,
 game_name TEXT NOT NULL DEFAULT '',
 tag_line TEXT NOT NULL DEFAULT '',
 platform_id TEXT NOT NULL,
 regional_route TEXT NOT NULL,
 auto_watch INTEGER NOT NULL DEFAULT 1 CHECK(auto_watch IN (0,1)),
 spectator_status TEXT NOT NULL DEFAULT '',
 last_error TEXT NOT NULL DEFAULT '',
 last_checked_at TEXT,
 next_poll_at TEXT,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 UNIQUE(guild_id,puuid)
);
CREATE INDEX riot_accounts_due ON riot_accounts(guild_id,auto_watch,next_poll_at);

CREATE TABLE riot_markets (
 market_id TEXT PRIMARY KEY REFERENCES markets(id),
 game_id TEXT NOT NULL,
 match_id TEXT NOT NULL,
 platform_id TEXT NOT NULL,
 regional_route TEXT NOT NULL,
 subject_puuid TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('watching','awaiting_result','settled','abandoned')),
 tracking_misses INTEGER NOT NULL DEFAULT 0,
 game_started_at TEXT,
 game_ended_at TEXT,
 next_poll_at TEXT,
 last_error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
-- One market per League game, per guild: the guard against a second poll pass
-- opening a duplicate market for a game already being watched.
CREATE UNIQUE INDEX riot_markets_game ON riot_markets(game_id);
CREATE INDEX riot_markets_due ON riot_markets(state,next_poll_at);

CREATE TABLE riot_market_subjects (
 market_id TEXT NOT NULL REFERENCES markets(id),
 puuid TEXT NOT NULL,
 discord_user_id TEXT NOT NULL,
 display_name TEXT NOT NULL DEFAULT '',
 platform_id TEXT NOT NULL,
 team_id INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(market_id,puuid)
);
