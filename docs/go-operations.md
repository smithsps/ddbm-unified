# Go service operations

One process does everything: it serves the small administrative interface and
its readiness endpoint, handles Discord interactions, and reconciles the
persistent market boards. The composition root is `cmd/ddbm`; it is the only
package that wires the concrete SQLite, Discord, and domain adapters together.
`internal/httpadmin` neither contains business SQL nor opens a database itself.

Build and run it with `mise run go-run`, or check it with `mise run go-check`
(gofmt, vet, tests).

## Required configuration

Copy `deploy/go/.env.example` to the deployment secret store and provide these
values:

- `GO_PUBLIC_BASE_URL` is the externally visible absolute URL. Register
  `<GO_PUBLIC_BASE_URL>/auth/discord/callback` in the Discord OAuth2 app.
- `GO_SESSION_SECRET` is at least 32 bytes of stable random secret material.
  Rotate it deliberately: rotation invalidates all admin sessions.
- `GO_ADMIN_USER_IDS` is a comma-separated Discord user-ID allowlist.
- `GO_DATABASE_PATH` is passed to the injected database adapter.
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

The remaining operational controls are `GO_DAILY_RESET_HOUR` (defaults to 9,
0–23), `GO_RECONCILE_INTERVAL` (default `5m`), `GO_OUTBOUND_TIMEOUT` (default
`10s`), `GO_SESSION_TTL` (default `8h`), and `GO_GATEWAY_ENABLED` (default
`false`). Durations use Go duration syntax.

League controls: `RIOT_BETTING_QUEUES` (comma-separated queue IDs, default
`420,440,400,490,710`), `RIOT_AUTO_WATCH_LIMIT` (default 40 accounts), and
`GO_RIOT_POLL_INTERVAL` (default `1m`).

`GO_DAILY_RESET_HOUR` is the UTC hour the economy day turns over; weekly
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

With `GO_GATEWAY_ENABLED=true` the process opens the gateway, registers the
guild command set (`/give`, `/token`, `/balance`, `/daily`, `/bet`) on start,
and answers interactions. Registration failures are logged and do not stop
startup: the previously registered commands stay in place.

Every interaction is acknowledged before any work runs, so a slow database can
never blow Discord's three-second deadline. Replies are ephemeral edits of that
acknowledgement.

## Market boards and reconciliation

Each market has one board message, tracked in `discord_market_messages` with
the nonce its buttons carry. A button whose nonce does not match the stored
board is refused, so a stale or forged custom ID is inert.

Every `GO_RECONCILE_INTERVAL` (and once at startup) the process:

1. locks markets whose betting window has closed, and
2. republishes every board whose message is missing, whose market has moved on,
   or which a bet marked dirty.

Failed publishes back off (30s doubling to 30m) and are retried by the same
pass, so a Discord outage repairs itself. A board Discord no longer has is
posted again rather than edited forever.

If a board is deleted from the channel, the admin UI's market recovery forgets
the message and republishes it on the spot.

## League auto-betting

Link accounts on the admin UI's **League** page: a Discord user ID plus a Riot
ID (`Name#TAG`) and platform. The Riot ID is resolved through Account-v1 when
you link it, so a typo fails immediately rather than becoming an account that
never appears in a game. Watching can be paused per account.

The poller needs `GO_GATEWAY_ENABLED=true`: without the gateway nobody can
place a bet, so it stays idle rather than posting boards nobody can use. The
admin League page still works, so accounts can be linked ahead of time.

Every `GO_RIOT_POLL_INTERVAL` the poller works in priority order, so a rate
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
