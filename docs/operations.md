# Operations

One process does everything: it serves the small administrative interface and
its readiness endpoint, handles Discord interactions, and reconciles the
persistent market boards. The composition root is `cmd/ddbm`; it is the only
package that wires the concrete SQLite, Discord, and domain adapters together.
`internal/httpadmin` neither contains business SQL nor opens a database itself.

Build and run it with `mise run dev`, or check it with `mise run check`
(gofmt, vet, tests).

## Required configuration

Copy `.env.example` to the deployment secret store and provide these values:

- `HTTP_ADDR` is the address the process listens on (default `:8080`).
- `PUBLIC_BASE_URL` is the externally visible absolute URL. Register
  `<PUBLIC_BASE_URL>/auth/discord/callback` in the Discord OAuth2 app.
- `COOKIE_SECURE` controls whether browsers return the session cookie over
  HTTPS only; it defaults from `PUBLIC_BASE_URL` and should normally be left
  unset outside loopback development.
- `SESSION_SECRET` is at least 32 bytes of stable random secret material.
  Rotate it deliberately: rotation invalidates all admin sessions.
- `ADMIN_USER_IDS` is a comma-separated Discord user-ID allowlist.
- `DATABASE_PATH` is passed to the injected database adapter.
- Discord OAuth needs `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET`, and
  `DISCORD_GUILD_ID`. `DISCORD_BOT_TOKEN` is **required even when the gateway
  is disabled**: admin authorization checks guild membership through the bot
  REST API, and the process refuses to start without it.
- `DISCORD_MARKET_CHANNEL_ID` is the channel market boards are posted to.
- `RIOT_API_KEY` enables League auto-betting. Leave it unset and the whole
  integration is off: no polling, no automatic markets, and the admin UI hides
  its League page.
- `DISCORD_APP_ID` is optional. It is resolved from the gateway when unset,
  but slash commands cannot be registered without it if the gateway is off.

The remaining operational controls are `DAILY_RESET_HOUR` (defaults to 9,
0–23), `RECONCILE_INTERVAL` (default `5m`), `OUTBOUND_TIMEOUT` (default
`10s`), `SESSION_TTL` (default `8h`), and `DISCORD_GATEWAY_ENABLED` (default
`false`). Durations use Go duration syntax.

League controls: `RIOT_BETTING_QUEUES` (comma-separated queue IDs, default
`420,440,400,490,710`), `RIOT_AUTO_WATCH_LIMIT` (default 40 accounts), and
`RIOT_POLL_INTERVAL` (default `1m`).

Role controls, all optional and all inert when unset:
`BETTING_ALERT_ROLE_ID` is the role `/bet alerts` grants and revokes and the
role a new market pings. `RECORD_ROLE_ORACLE`, `RECORD_ROLE_HOT_HAND`,
and `RECORD_ROLE_HIGH_ROLLER` are the roles that follow each betting record
holder. They are separate variables rather than one list so a typo cannot
silently move every record onto the wrong role. The bot's own role must sit
above every role it hands out, or Discord refuses the grant.

`DAILY_RESET_HOUR` is the UTC hour the economy day turns over; weekly
windows start on Monday at the same hour. It windows every daily/weekly vanity
limit and the daily coin claim, so changing it on a live database re-windows
in-flight limits. The legacy Elixir app used 11:00 UTC.

Use HTTPS in deployments. `http://` callback URLs are accepted only for
loopback (`localhost`, `127.0.0.1`, or `::1`) development/test endpoints; the
session cookie is then deliberately non-Secure so a browser can return it.
Public HTTP and insecure cookies on HTTPS URLs are rejected at startup.

## Access model

Sign-in uses Discord OAuth2 with only the `identify` scope. The authorization
state is HMAC-authenticated and bound to a short-lived, HttpOnly browser
cookie. The resulting admin session is HMAC-authenticated, HttpOnly, SameSite
Lax, and contains no Discord access token. Every protected request checks both
the configured allowlist and an injected authoritative configured-guild
membership lookup. Removing a user from either takes effect immediately.

All state-changing admin forms carry a per-session CSRF token. Economy
adjustments and market recovery include the authenticated actor ID when calling
their injected service, allowing the domain adapter to audit the action.

## Health and rollout

`GET /healthz` returns JSON. It is `200` only when the injected database/schema
check passes and `503` otherwise. Discord status is returned as informational
(`ok`, `unavailable`, or adapter-specific text) and does not make database
readiness fail. Configure the platform readiness probe for `/healthz`.

The Dockerfile builds `CMD_PACKAGE`, which already defaults to `./cmd/ddbm`.
Configure `/healthz` as the platform or load-balancer HTTP readiness probe;
the distroless container intentionally does not include a shell probe client.

## Discord behaviour

With `DISCORD_GATEWAY_ENABLED=true` the process opens the gateway, registers the
guild command set (`/give`, `/token`, `/balance`, `/daily`, `/bet`, `/admin`) on
start, and answers interactions. Registration failures are logged and do not
stop startup: the previously registered commands stay in place.

`/admin` is visible only to members with Discord's Administrator permission.
Its actions are still checked against `ADMIN_USER_IDS`, which remains the
authoritative authorization allowlist. It manages economy adjustments, market
recovery, League accounts, and role menus. Destructive actions present an
ephemeral Confirm/Cancel prompt bound to the initiating admin and expire after
five minutes; a bot restart cancels pending prompts.

Every interaction is acknowledged before any work runs, so a slow database can
never blow Discord's three-second deadline. Replies are ephemeral edits of that
acknowledgement.

## Market boards and reconciliation

Each market has one board message, tracked in `discord_market_messages` with
the nonce its buttons carry. A button whose nonce does not match the stored
board is refused, so a stale or forged custom ID is inert.

Every `RECONCILE_INTERVAL` (and once at startup) the process:

1. locks markets whose betting window has closed,
2. expires waiting next-game markets, folds finished markets into daily rollups,
   publishes those rollups, then removes their old boards and alert pings,
3. republishes every board whose message is missing, whose market has moved on,
   or which a bet marked dirty,
4. republishes any published role menu that has changed,
5. grants and revokes the betting alert role, and
6. recalculates the betting records and moves their roles.

Failed publishes back off (30s doubling to 30m) and are retried by the same
pass, so a Discord outage repairs itself. A board Discord no longer has is
posted again rather than edited forever.

If a board is deleted from the channel, the admin UI's market recovery forgets
the message and republishes it on the spot.

## Role menus

A role menu is one posted message with a single **Pick your roles** button.
Clicking it opens a private panel where a member toggles the menu's roles;
each toggle answers with a fresh private panel showing the new state. Only the
roles actually on the menu can be toggled — the custom ID is user-supplied
data, so a crafted button naming any other role is refused.

Build menus on the admin UI's **Role menus** page. A menu is not posted when it
is created: finish adding roles, then press **Post the message**. After that,
every change refreshes the message, and the reconciliation pass repairs it if
Discord was unavailable at the time. Deleting a menu deletes its message; if
that call fails the menu is still gone and its orphaned buttons are inert,
because the nonce no longer resolves.

The role picker on the page comes from Discord. If Discord is unavailable the
page still works — it falls back to a free-text role ID.

## Betting in the market channel

**Bet Win/Loss** opens a private slip with 25, 50, 100, **Max bet**, and
**Custom…** amounts. A winner always profits at least their stake, up to 1,000
coins; **Max bet** tops your stake up to that 1,000, limited by your balance.
Presets add to an existing stake on the same side and
refresh the slip in place. Amounts above your balance are disabled; below 25
coins the slip offers **🎁 Claim daily**. The payout estimate uses the current
pools and can change before settlement. You cannot switch sides after betting.
A game's subjects can bet Win, but cannot bet Loss on their own game, including
every tracked subject in a shared game. Props without subjects are unaffected.

Resolved and canceled markets fold into one rollup per economy day, with
additional parts if needed. League entries include both teams, in
Top-to-Support order from the positions Riot records for the finished match.
A live board has no positions to read, so it guesses: Smite marks the jungler
and the rest come from each champion's position play rates (Meraki Analytics'
community data, refreshed daily), falling back to Data Dragon class tags for a
champion that data does not cover yet. If Meraki is unreachable the board
still works, with tag-based guesses. Boards and their alert pings are deleted
only after the rollup has been posted.
Boards already finished before this upgrade are left alone.

Locked, live League boards offer **🎲 Bet on <name>'s next game** for each
subject. There is at most one waiting market per player; further clicks link
to it. Bets carry over when the player starts an eligible game. When several
waiting subjects join the same team in a game, the oldest market is used and
the others are refunded. Skipped queues, late discovery, and opposing tracked
teams leave waiting markets waiting. A waiting market with no game after
12 hours is canceled and all stakes are refunded.

## Betting alerts

Set `BETTING_ALERT_ROLE_ID` to show the **🔔** toggle on every board. Clicking
it enables alerts until the next economy day; clicking again turns them off.
Without that setting the button is hidden and alerts are inert.

`/bet alerts on` grants `BETTING_ALERT_ROLE_ID` until the next economy-day
boundary; `/bet alerts off` gives it straight back. When a market opens and at
least one member is subscribed, the market channel gets one short ping message.
It is deliberately separate from the board, which is edited many times and must
never re-notify anyone.

A failed Discord call never loses the subscription: the row stands and the
reconciliation pass grants the role. A lapsed subscription is deleted only
after its role has actually been removed, so an outage cannot strand the role.

## Betting records

Three records track League betting, and each can move a Discord role:

| Record | Held by | Qualifies |
| --- | --- | --- |
| The Oracle | best accuracy over the last 10 picks | at least 5 picks |
| Hot Hand | longest current winning streak | at least 2 in a row |
| High Roller | largest net profit | profit above zero |

Only markets the Riot poller resolved by itself count. Props and anything an
admin resolved are excluded from every metric, including profit, so a record
cannot be handed out by resolving a market by hand. `/bet records` shows the
current holders.

Ties break on the record's own metric, then overall accuracy, volume, profit,
and finally the lower Discord snowflake, so a tie does not make the role flap
between two equally-qualified members.

## League auto-betting

Link accounts on the admin UI's **League** page: a Discord user ID plus a Riot
ID (`Name#TAG`) and platform. The Riot ID is resolved through Account-v1 when
you link it, so a typo fails immediately rather than becoming an account that
never appears in a game. Watching can be paused per account.

The poller needs `DISCORD_GATEWAY_ENABLED=true`: without the gateway nobody can
place a bet, so it stays idle rather than posting boards nobody can use. The
admin League page still works, so accounts can be linked ahead of time.

Every `RIOT_POLL_INTERVAL` the poller works in priority order, so a rate
limit costs discovery rather than settlement:

1. **Settle** games that have finished.
2. **Track** games in progress.
3. **Discover** new games for watched accounts.

A live game opens a market when it is in an allowed queue, is less than five
minutes old, has at least one watched member in it, and has no watched members
on opposing teams. The market is titled after the players, locks five minutes
after the game starts, and is created by `system`, so only an admin can lock,
resolve, or cancel it by hand.

Tracking needs **two consecutive** conclusive misses before calling a game
over; an API outage is inconclusive and never counts as one. Once the game
ends, the Match-v5 result settles the market: the resolver is audited as
`riot` and the confirmer as `system`, which keeps the store's rule that
nobody confirms their own call.

Two outcomes are not a normal settlement:

- **Remake** (under five minutes) cancels the market and refunds every stake.
- **No result within 45 minutes** marks the market abandoned, posts a notice in
  the market channel, and leaves it for a human to `/bet resolve` or
  `/bet cancel`. Stakes stay in escrow: the game may really have happened, and
  guessing is worse than asking.

## Importing the legacy Elixir database

`cmd/ddbm-import` is the cutover tool. It reads a legacy Elixir database and
writes it into the Go schema in a single transaction, so a failure leaves the
destination untouched. It is safe to re-run: every insert is keyed on a
deterministic legacy identifier.

```
go run ./cmd/ddbm-import -from /path/legacy.sqlite -to /path/ddbm.db \
  -guild <discord guild id> [-reset-hour 9] [-dry-run]
```

`-guild` is required because the legacy coin ledger, token ledger, and Riot
links predate the per-guild columns the Go schema uses everywhere.
`-reset-hour` must match `DAILY_RESET_HOUR`: it windows every imported token
claim, and a mismatch would re-window in-flight limits.

What comes across: guild members, the vanity token ledger, the coin ledger and
the balances it sums to, settled markets with their bets and settlement lines
(including League history, which keeps the betting records meaningful), Riot
account links, role menus with their posted message, alert subscriptions, and
record holders. What does not: OAuth users (the Go admin UI is session-only),
stream sessions, sanctions, and Oban jobs.

Two details worth knowing:

- The legacy coin ledger's reference was unique per member; the Go one is
  unique per guild. Imported entries therefore get a `legacy:<id>:<reason>`
  reference rather than the old one, and the old reason is preserved inside it.
- The betting pool was implicit in the Elixir settlement rows and is a real
  account here. The importer seeds it from the summed pool deltas, so the first
  Go settlement does not mint coins the pool could have funded.

**Unsettled markets are closed out.** A market that was still taking or holding
bets has no counterpart once the Elixir app is gone, so the importer credits
every open stake back and does not import the market. The report names each one
it called off. Money is conserved either way — nothing is destroyed — and the
refund is keyed on the bet, so a second run does not pay it twice.

Run it against a copy first, read the report, then run it for real. Because two
processes sharing one Discord application ID overwrite each other's slash
commands, the cutover is a hard one: stop the Elixir app before starting the Go
one.

## Voice rooms

Use `/admin voice category channel:<category>` to enable `/room create`. The bot
needs Manage Channels, Manage Roles, Move Members, and Mute Members in that category.
Room owners can mute members in their room, and change visibility and invite members
with `/room visibility` and `/room invite`.
Locking assumes the category grants access through `@everyone`, rather than a member role.

Use `/admin voice hub channel:<voice channel>` after setting the category. The bot
also needs Move Members on the hub. Joining the hub creates an open room and moves
you in, or returns you to your existing room. Omit `/room create`'s name to generate
one too. Generated champion names come from `internal/domain/roomnames.go`;
`/admin voice names enabled:false` switches to owner names (server nickname, global
display name, then username). Set `enabled:true` to restore champion names.

Empty rooms are deleted after two consecutive reconcile sweeps, tied to
`RECONCILE_INTERVAL`: they survive at least one full interval after creation or the
last member leaving. Unknown gateway occupancy is skipped. `/admin voice disable`
clears the hub and prevents new rooms while existing rooms continue to be cleaned up.
