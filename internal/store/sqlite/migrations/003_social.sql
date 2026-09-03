-- Self-service role menus, betting alert subscriptions, and the three Riot
-- betting records. Each of these owns a Discord side effect (a posted message
-- or a granted role), so each row carries the state needed to reconcile that
-- side effect independently of the interaction that caused it.

-- A role menu is one posted message with a launcher button. The projection
-- columns mirror discord_market_messages so the same publish/retry logic
-- applies: bump revision on any change, and the reconcile pass edits the
-- message until applied_revision catches up.
CREATE TABLE role_menus (
 id TEXT PRIMARY KEY,
 guild_id TEXT NOT NULL,
 channel_id TEXT NOT NULL,
 title TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 nonce TEXT NOT NULL,
 -- published is set the first time an admin posts the menu. Until then the
 -- reconciliation pass leaves it alone, so a half-built menu is never posted
 -- into a channel by a background loop.
 published INTEGER NOT NULL DEFAULT 0 CHECK(published IN (0,1)),
 message_id TEXT,
 revision INTEGER NOT NULL DEFAULT 1,
 applied_revision INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'pending',
 last_error TEXT NOT NULL DEFAULT '',
 attempt INTEGER NOT NULL DEFAULT 0,
 next_retry_at TEXT,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX role_menus_guild ON role_menus(guild_id, created_at);

CREATE TABLE role_menu_options (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 menu_id TEXT NOT NULL REFERENCES role_menus(id) ON DELETE CASCADE,
 role_id TEXT NOT NULL,
 label TEXT NOT NULL,
 emoji TEXT NOT NULL DEFAULT '',
 position INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL,
 UNIQUE(menu_id, role_id)
);
CREATE INDEX role_menu_options_order ON role_menu_options(menu_id, position, id);

-- A betting alert subscription is a self-service opt-in that expires at the
-- next economy-day boundary. role_applied records whether the Discord role has
-- actually been granted, so a failed REST call is retried rather than lost.
CREATE TABLE betting_alerts (
 guild_id TEXT NOT NULL,
 user_id TEXT NOT NULL,
 expires_at TEXT NOT NULL,
 role_applied INTEGER NOT NULL DEFAULT 0 CHECK(role_applied IN (0,1)),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(guild_id, user_id)
);
CREATE INDEX betting_alerts_expiry ON betting_alerts(guild_id, expires_at);

-- One row per record per guild. A record with no qualifying holder is kept
-- with active=0 until its Discord role has been taken away, which is what
-- role_user_id tracks: it is the member the role is currently granted to.
CREATE TABLE betting_records (
 guild_id TEXT NOT NULL,
 record TEXT NOT NULL CHECK(record IN ('oracle','hot_hand','high_roller')),
 user_id TEXT NOT NULL,
 metric INTEGER NOT NULL DEFAULT 0,
 details TEXT NOT NULL DEFAULT '{}',
 active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
 role_user_id TEXT,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(guild_id, record)
);
