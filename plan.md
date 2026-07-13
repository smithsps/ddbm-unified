# DDBM: Stream-tracking fixes + Coin economy + Betting — Implementation Plan

## Context

Phoenix 1.8 umbrella app (SQLite via `ecto_sqlite3`, Oban with `Oban.Engines.Lite`):

- `apps/ddbm` — core contexts (`Ddbm.Tokens`, `Ddbm.Discord`, `Ddbm.Accounts`), `Ddbm.Repo`, Oban workers.
- `apps/ddbm_web` — LiveView UI (dashboard, leaderboard, log, give, admin), Discord OAuth via Ueberauth.
- `apps/ddbm_discord` — Nostrum bot: `DdbmDiscord.Consumer` (gateway events), `DdbmDiscord.CommandSyncer` (slash command registration), commands in `apps/ddbm_discord/lib/ddbm_discord/commands/`.

Read `CLAUDE.md` and follow its conventions strictly (HEEx rules, LiveView streams, `to_form`, no `is_` predicates, etc.).

Existing economy concepts to be aware of:
- `Ddbm.Tokens` — **vanity tokens** (carry/leader/streamer/toxic), minted on give, sender never debited, rate-limited daily/weekly. **Do not change their semantics.** Reuse `Ddbm.Tokens.beginning_of_day/1` and `beginning_of_week/1` for all "economy day" boundaries.
- `Ddbm.Discord.StreamSession` — stream sessions recorded from PRESENCE_UPDATE events (currently buggy, fixed in Phase 0).
- Oban queues already configured in `config/config.exs`: `discord: 3, default: 10, betting: 5`.
- `Application.get_env(:ddbm_discord, :bot_channel_id)` — announcement channel (see `apps/ddbm_discord/lib/ddbm_discord/helpers/interaction.ex`).
- Admin check pattern: `apps/ddbm_web/lib/ddbm_web/live/admin_live.ex` `is_admin?/1` (reads `:ddbm_web, :admin_discord_ids` CSV). Extract this into a shared helper when you need it in more than one place; also rename to `admin?/1` per conventions.

**Do not touch**: `.env`, `flake.nix`, `scripts/` (uncommitted work in progress owned by the user). **Do not commit or push** — leave all changes in the working tree for review.

Verification: `mix precommit` (compile with warnings-as-errors, format, test) must pass at the end of every phase. Write context tests as you go — the payout and cap math especially.

---

## Phase 0 — Fixes and hygiene

1. **`config/runtime.exs`**: the bot currently starts in test because `config :ddbm_discord, start_bot: true` fires whenever `DISCORD_TOKEN` is present, overriding `config/test.exs`. Guard it: only set `start_bot: true` when `config_env() != :test`.
2. **Stale test**: `apps/ddbm_web/test/ddbm_web/controllers/page_controller_test.exs` asserts the Phoenix boilerplate text and fails. Replace the assertion with something real (e.g. the page contains the Discord login link `/auth/discord`).
3. **Stream tracking crashes** — `apps/ddbm_discord/lib/ddbm_discord/consumer.ex`, `handle_presence_update/2`: raw gateway activity maps only contain keys Discord sent; dot-access (`activity.url`, `activity.details`, `activity.state`, `activity.timestamps`) raises `KeyError` for plain Discord "Go Live" streams. Use `Map.get/2` for every optional activity field (`url`, `details`, `state`, `timestamps`; treat only `type` and `name` as reliably present).
4. **Stale open sessions**: if the bot restarts while someone streams (or they stop while it's offline), the open `stream_session` never gets `ended_at`, and `Discord.streaming?/2` then returns true forever, blocking all future session records for that user. On the `:READY` event, close every open stream session (set `ended_at: DateTime.utc_now()`). Add `Ddbm.Discord.close_all_open_streams/0` for this. (Losing a bit of stream time on restart is acceptable; permanently wedged tracking is not.)
5. **Game switch while streaming**: in the `{activity, true}` branch, update the current open session's `stream_name`/`game_name`/`details`/`state` if they changed (fetch the open session, `Repo.update`). Keep it one session — don't split.
6. Small cleanups while there:
   - `Ddbm.Discord.search_members/2` and `Ddbm.Accounts.search_users_by_username/1`: escape `%` and `_` in the user-supplied LIKE pattern.
   - `DdbmWeb.DashboardLive.mount/3` loads all transactions twice to compute totals; replace with SQL `sum` aggregates in `Ddbm.Tokens`.

---

## Phase 1 — `Ddbm.Economy` context (coins ledger + faucets)

New context in `apps/ddbm/lib/ddbm/economy.ex` + schemas under `apps/ddbm/lib/ddbm/economy/`.

### Config

`Ddbm.Economy.Config` module with functions returning knobs (compile-time defaults, overridable via `Application.get_env(:ddbm, Ddbm.Economy, [])`):

| Knob | Default |
|---|---|
| `starting_grant` | 500 |
| `daily_claim` | 50 |
| `stream_reward_per_15_min` | 10 |
| `stream_reward_daily_cap` | 120 |
| `stream_minimum_seconds` | 600 |
| `house_match_cap` (max stake per bet; absolute cap in this phase) | 250 |
| `daily_house_stake_cap` (per user) | 500 |
| `match_exposure_cap` (max net house loss per match) | 500 |
| `default_locks_in_minutes` | 10 |
| `max_open_matches_per_creator` | 2 |

### Schema: `ledger_entries`

- `user_id` (string, discord id — consistent with `transactions`), `amount` (signed integer, nonzero), `reason` (string enum: `starting_grant | daily_claim | stream_reward | bet_stake | bet_payout | bet_refund | admin_adjust`), `ref_id` (string, nullable — bet id, match id, stream session id, or economy-day date), `inserted_at`.
- Indexes: `(user_id)`, and **unique** `(user_id, reason, ref_id)` for idempotency — one `daily_claim` per user per economy-day (ref_id = the `beginning_of_day` date as ISO string), one `stream_reward` per session (ref_id = session id).

### API (all money movement through these; debits inside `Ecto.Multi` with a balance check in the same transaction)

- `balance(user_id)` — `sum(amount)`, 0 if no rows.
- `ensure_starting_grant(user_id)` — idempotent (reason+ref_id unique, ref_id `"grant"`). Call on first OAuth login (`Accounts.create_or_update_user_from_discord` create path) and lazily from `/daily`/bet placement for users who only use Discord.
- `claim_daily(user_id)` — `{:ok, entry} | {:error, :already_claimed}`, keyed to `Tokens.beginning_of_day/1`.
- `award_stream_reward(session)` — computes `duration = ended_at - started_at`; nothing if `< stream_minimum_seconds`; reward = `div(duration_seconds, 900) * stream_reward_per_15_min`, then clamped so the user's total `stream_reward` amount since `beginning_of_day` does not exceed `stream_reward_daily_cap`. Idempotent per session.
- `debit(user_id, amount, reason, ref_id)` / `credit(...)` — internal building blocks; debit fails with `{:error, :insufficient_balance}`.

### Stream reward wiring

Oban worker `Ddbm.Workers.StreamRewardWorker` (queue `:default`) taking a `stream_session_id`; enqueued from `Ddbm.Discord.end_stream/2` when a session closes. The Phase-0 READY cleanup should **also** enqueue reward jobs for the sessions it closes (they earned their time).

### Tests

Balance math, idempotent grant/claim, stream reward rounding + daily cap + minimum duration, debit-insufficient-balance, day-boundary behavior around 11:00 UTC.

---

## Phase 2 — Betting (`Ddbm.Betting` context)

### Schemas

`matches`:
- `guild_id`, `title`, `subject_discord_id` (whose game it is, nullable for generic wagers), `created_by` (discord id), `state` (string: `open | locked | resolved | canceled`), `outcome` (nullable string: `win | lose`), `locks_at` (utc_datetime), `resolved_by`, `confirmed_by` (nullable), `discord_message_id`, `discord_thread_id` (nullable strings).

`bets`:
- `match_id`, `user_id`, `side` (`win | lose`), `amount` (integer > 0), `payout` (nullable integer — winnings excluding returned stake), `status` (`active | won | lost | refunded`).
- Unique `(match_id, user_id)` — one bet per user per match (keeps payout math and UI simple; reject a second bet with `{:error, :already_bet}`).

### Rules (enforce in context functions, inside `Ecto.Multi`; never trust the caller)

**`open_match(attrs)`**: creator must have < `max_open_matches_per_creator` matches in `open`/`locked`. `locks_at` = now + `locks_in` minutes (param, default from config).

**`place_bet(match, user_id, side, amount)`** — single `Ecto.Multi`:
1. Match state is `open` **and** `DateTime.utc_now() < locks_at` (check both — the auto-lock is a timestamp, not a background job; treat a past `locks_at` as locked everywhere).
2. `0 < amount <= house_match_cap`.
3. User's summed bet stakes since `Tokens.beginning_of_day/1` + `amount` `<= daily_house_stake_cap`.
4. If `user_id == subject_discord_id`, side must be `win`.
5. No existing bet on this match.
6. Debit escrow: ledger entry `bet_stake`, amount `-amount`, ref bet id — fails on insufficient balance.

**`lock_match(match, actor)`**: actor is creator or admin; `open → locked`.

**`resolve_match(match, outcome, actor)`**: actor is creator or admin; state `open` or `locked` → `resolved`. If the actor has a bet on the match, resolution is **pending confirmation**: store `outcome` + `resolved_by` but pay out only after `confirm_resolution(match, confirmer)` where confirmer is any *other* bettor or an admin (set `confirmed_by`). If the resolver has no stake, pay out immediately.

**Payout math** (write this exactly; unit-test it):
- `winning_stakes = sum(bets where side == outcome)`, `losing_stakes = sum(bets where side != outcome)`.
- Intended winnings = 1:1 → `winning_stakes`. Intended house net loss = `winning_stakes - losing_stakes`.
- `allowed_winnings = min(winning_stakes, losing_stakes + match_exposure_cap)`.
- Per winner: stake returned + `floor(stake * allowed_winnings / winning_stakes)` winnings (integer division; remainder is simply not minted). Ledger: one `bet_payout` entry per winner of `stake + winnings`, ref bet id.
- Losers: stake already escrowed — no entry, `status: lost`.
- No winners: all stakes stay burned. No bets at all: just mark resolved.

**`cancel_match(match, actor)`**: creator or admin, any pre-resolved state → `canceled`; refund every active bet (`bet_refund` ledger entry, `status: refunded`).

Idempotency: payouts/refunds use the `(user_id, reason, ref_id)` unique index with ref = bet id, and the whole resolution runs in one transaction — re-running resolution must be impossible (guard on state) and harmless if attempted.

### Tests

Every rule above, plus payout scenarios: balanced two-sided match (cap doesn't bind), one-sided pile-on (pro-rata scaling, e.g. 5×250 on the winner and nothing opposite → each gets stake + 100), rounding remainders, resolver-with-stake needs confirmation, cancel refunds, late bet rejected once `locks_at` passes even in `open` state.

---

## Phase 3 — Discord interface

### Commands (register in `DdbmDiscord.CommandSyncer`, dispatch in `Consumer`, modules under `commands/`)

- `/balance` — coin balance + today's remaining bet allowance.
- `/daily` — claim, friendly error if already claimed (show time until next reset).
- `/bet open title:<str> [subject:<user>] [locks_in:<int minutes>]`
- `/bet place` exists as buttons (below); optionally also `side:<win|lose> amount:<int>` subcommand for command purists.
- `/bet lock`, `/bet resolve outcome:<win|lose>`, `/bet cancel` — act on the creator's most recent active match, or take an optional match id. Creator/admin only (admin ids from `:ddbm_web, :admin_discord_ids`).

### Live match embed

On `open_match`, post one embed to `bot_channel_id` and store `discord_message_id`:
- Title, subject, creator, `locks_at` (use Discord relative timestamp markup `<t:unix:R>` so the countdown renders client-side), and a per-side tally: total coins + bettor display names (via `Ddbm.Discord.get_display_name/2`).
- Color by state: green `open`, yellow `locked`/pending confirmation, gray `resolved`/`canceled`.
- **Buttons** (message components): `Bet WIN` / `Bet LOSE` → **modal** with amount input; on submit call `Betting.place_bet/4` and reply ephemerally with success or the specific error (insufficient balance, cap exceeded, locked, already bet…). If resolution is pending confirmation, swap buttons for a `Confirm outcome` button (enabled for other bettors/admins).
- Edit the embed message after every state change or bet. A single `GenServer` (e.g. `DdbmDiscord.MatchBoard`) should serialize edits per match to avoid clobbering.
- On resolve: final embed edit + a results message pinging winners with payouts.

Nostrum notes: interaction components arrive as `INTERACTION_CREATE` with `data.custom_id` — encode `"bet:<match_id>:<side>"` etc. in `custom_id`s. Check Nostrum 0.10 docs in `deps/nostrum` for component/modal payload shapes rather than guessing.

Bot ↔ web coupling: `ddbm_discord` already depends on `ddbm`; put all rules in `Ddbm.Betting` so the web UI (Phase 4) and bot share one brain. For embed updates triggered from web actions, publish on Phoenix.PubSub (`Ddbm.PubSub`) and subscribe in the bot app.

### Auto-lock sweep

Oban cron (every minute, queue `:betting`): transition matches with `state == "open"` and `locks_at <= now` to `locked`, and push embed updates. (Bets are already safe without it via the `locks_at` check; this is just for the visual state flip.)

---

## Phase 4 — Web UI

- `BettingLive` at `/betting` (authenticated `live_session`): open/locked matches with live tallies (subscribe to PubSub topic per guild; use LiveView streams for the match list), bet form (respecting all the same context rules), match history with outcomes and payouts.
- Dashboard: add a coin balance card (alongside vanity token cards) + a `Claim daily` button when unclaimed.
- Leaderboard: add a "Coins" tab — balance ranking, and a profit/loss column from bet entries (`bet_payout + bet_refund + bet_stake` sums per user).
- Follow existing UI patterns (`TokenComponents`, daisyUI-on-Tailwind theme classes like `bg-base-100`, `text-base-content` — mirror `LeaderboardLive`/`DashboardLive`).

---

## Out of scope (do not build now)

- Riot API integration (auto-detect matches, auto-resolve) — future phase.
- Pari-mutuel overflow pools, seasons/resets, coinflip duels.

## Definition of done

- `mix precommit` clean.
- Context test coverage for Phase 1 + 2 rules and payout math (these are the money paths — be thorough).
- Manual sanity check: `mix phx.server` boots; describe (in your final report) the end-to-end flow you verified and anything you could not verify without a live Discord guild.
- No commits; leave the working tree for review. Do not modify `.env`, `flake.nix`, or `scripts/`.
