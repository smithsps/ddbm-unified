PRAGMA foreign_keys = ON;

CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL);
CREATE TABLE guild_members (guild_id TEXT NOT NULL, user_id TEXT NOT NULL, display_name TEXT NOT NULL DEFAULT '', joined_at TEXT, updated_at TEXT NOT NULL, PRIMARY KEY(guild_id,user_id));

-- Accounts cache the balance. Every change must have a matching signed ledger row.
CREATE TABLE coin_accounts (guild_id TEXT NOT NULL, user_id TEXT NOT NULL, kind TEXT NOT NULL DEFAULT 'member' CHECK(kind IN ('member','market_pool')), balance INTEGER NOT NULL DEFAULT 0 CHECK(balance >= 0), updated_at TEXT NOT NULL, PRIMARY KEY(guild_id,user_id));
CREATE TABLE coin_ledger (
 id INTEGER PRIMARY KEY AUTOINCREMENT, guild_id TEXT NOT NULL, account TEXT NOT NULL,
 amount INTEGER NOT NULL CHECK(amount <> 0), reason TEXT NOT NULL, ref TEXT NOT NULL,
 request_key TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL,
 UNIQUE(guild_id,reason,ref), UNIQUE(request_key)
);
CREATE INDEX coin_ledger_account ON coin_ledger(guild_id,account,id);

CREATE TABLE operation_receipts (request_key TEXT PRIMARY KEY, operation TEXT NOT NULL, resource_id TEXT NOT NULL DEFAULT '', payload TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
CREATE TABLE vanity_claims (id INTEGER PRIMARY KEY AUTOINCREMENT,guild_id TEXT NOT NULL,giver_id TEXT NOT NULL,recipient_id TEXT NOT NULL,kind TEXT NOT NULL CHECK(kind IN ('carry','leader','streamer','toxic')),request_key TEXT NOT NULL UNIQUE,claimed_at TEXT NOT NULL,daily_window TEXT NOT NULL,weekly_window TEXT NOT NULL,CHECK(giver_id <> recipient_id));
CREATE INDEX vanity_daily ON vanity_claims(guild_id,giver_id,kind,daily_window);
CREATE INDEX vanity_weekly ON vanity_claims(guild_id,giver_id,kind,weekly_window);

CREATE TABLE markets (
 id TEXT PRIMARY KEY, guild_id TEXT NOT NULL, creator_id TEXT NOT NULL, subject_id TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL, win_label TEXT NOT NULL, lose_label TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('open','locked','pending_confirmation','resolved','canceled')),
 winning_side TEXT CHECK(winning_side IN ('win','lose')), resolved_by TEXT, locks_at TEXT,
 created_at TEXT NOT NULL, resolved_at TEXT, confirmed_at TEXT, confirmed_by TEXT, revision INTEGER NOT NULL DEFAULT 1,
 payout_snapshot TEXT NOT NULL DEFAULT '', audit_json TEXT NOT NULL DEFAULT ''
);
CREATE INDEX markets_guild_state ON markets(guild_id,state,created_at);
CREATE TABLE bets (
 id INTEGER PRIMARY KEY AUTOINCREMENT,market_id TEXT NOT NULL REFERENCES markets(id),user_id TEXT NOT NULL,
 side TEXT NOT NULL CHECK(side IN ('win','lose')), stake INTEGER NOT NULL CHECK(stake > 0),status TEXT NOT NULL CHECK(status IN ('escrowed','won','lost','refunded')) DEFAULT 'escrowed',winnings INTEGER NOT NULL DEFAULT 0 CHECK(winnings >= 0),created_at TEXT NOT NULL,updated_at TEXT NOT NULL,UNIQUE(market_id,user_id)
);
CREATE TABLE bet_requests (request_key TEXT PRIMARY KEY,bet_id INTEGER NOT NULL REFERENCES bets(id));
CREATE TABLE market_events (id INTEGER PRIMARY KEY AUTOINCREMENT,market_id TEXT NOT NULL REFERENCES markets(id),revision INTEGER NOT NULL,actor_id TEXT NOT NULL,event_type TEXT NOT NULL,payload TEXT NOT NULL DEFAULT '',request_key TEXT NOT NULL UNIQUE,created_at TEXT NOT NULL,UNIQUE(market_id,revision));
CREATE TABLE settlement_aggregates (market_id TEXT PRIMARY KEY REFERENCES markets(id),resolver_id TEXT NOT NULL,confirmer_id TEXT NOT NULL,algorithm TEXT NOT NULL,winning_pool INTEGER NOT NULL,losing_pool INTEGER NOT NULL,capped_profit INTEGER NOT NULL,profit INTEGER NOT NULL,pot_surplus INTEGER NOT NULL,topup INTEGER NOT NULL,pool_draw INTEGER NOT NULL,minted INTEGER NOT NULL,pool_delta INTEGER NOT NULL,created_at TEXT NOT NULL,CHECK(topup = profit-capped_profit),CHECK(minted = topup-pool_draw),CHECK(pool_delta = pot_surplus-pool_draw));
CREATE TABLE settlement_lines (market_id TEXT NOT NULL REFERENCES markets(id),user_id TEXT NOT NULL,stake INTEGER NOT NULL,payout INTEGER NOT NULL,profit INTEGER NOT NULL,won INTEGER NOT NULL CHECK(won IN(0,1)),created_at TEXT NOT NULL,PRIMARY KEY(market_id,user_id));
CREATE TABLE discord_market_messages (market_id TEXT PRIMARY KEY REFERENCES markets(id),channel_id TEXT NOT NULL,message_id TEXT,nonce TEXT NOT NULL,desired_revision INTEGER NOT NULL DEFAULT 1,applied_revision INTEGER NOT NULL DEFAULT 0,status TEXT NOT NULL DEFAULT 'pending',last_error TEXT NOT NULL DEFAULT '',attempt INTEGER NOT NULL DEFAULT 0,next_retry_at TEXT,updated_at TEXT NOT NULL);

CREATE TRIGGER coin_ledger_no_update BEFORE UPDATE ON coin_ledger BEGIN SELECT RAISE(ABORT,'coin ledger is append-only'); END;
CREATE TRIGGER coin_ledger_no_delete BEFORE DELETE ON coin_ledger BEGIN SELECT RAISE(ABORT,'coin ledger is append-only'); END;
CREATE TRIGGER coin_accounts_nonnegative BEFORE UPDATE OF balance ON coin_accounts WHEN NEW.balance < 0 BEGIN SELECT RAISE(ABORT,'account balance cannot be negative'); END;
CREATE TRIGGER bets_side_immutable BEFORE UPDATE OF side ON bets BEGIN SELECT RAISE(ABORT,'bet side is immutable'); END;
CREATE TRIGGER market_events_no_update BEFORE UPDATE ON market_events BEGIN SELECT RAISE(ABORT,'market events are append-only'); END;
CREATE TRIGGER market_events_no_delete BEFORE DELETE ON market_events BEGIN SELECT RAISE(ABORT,'market events are append-only'); END;
CREATE TRIGGER settlement_lines_no_update BEFORE UPDATE ON settlement_lines BEGIN SELECT RAISE(ABORT,'settlement lines are append-only'); END;
CREATE TRIGGER settlement_lines_no_delete BEFORE DELETE ON settlement_lines BEGIN SELECT RAISE(ABORT,'settlement lines are append-only'); END;
