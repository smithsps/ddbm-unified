# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this is

DDBM is a Discord community app for a friend group: members earn and gift
**vanity tokens** (carry/leader/streamer/toxic), a **coin economy with match
betting** lets them wager on League games (auto-resolved via the Riot API) and
one-off prop bets, **role menus** let them pick their own roles, and a small web
admin surface sits behind Discord OAuth.

Go 1.24 (toolchain pinned to 1.27 in `mise.toml`), SQLite via `modernc.org/sqlite`
(pure Go, no cgo), `bwmarrin/discordgo`, `go-chi/chi`, `log/slog`,
`html/template`, and `embed`. One binary runs the bot, the reconciliation loop,
and the admin server.

This repository previously held a Phoenix umbrella app. It was removed in favour
of this rewrite; the Elixir tree is in git history, and `cmd/ddbm-import` copies
a legacy Elixir database into the Go schema.

## Architecture

Ports and adapters. The direction of every import is inward.

- **`internal/domain`** — pure rules, no I/O: vanity limits and day/week
  windows, the legacy payout algorithm, the betting-record calculation, and
  the row types the store persists.
- **`internal/store/sqlite`** — the only SQL. Writers are serialized behind a
  process mutex and start with `BEGIN IMMEDIATE`.
- **`internal/ports`** — the Discord and Clock boundaries. **No discordgo types
  here**: that is what lets the whole application layer be tested without a
  gateway.
- **`internal/app`** — the application layer. Implements `ports.Handler`, owns
  the reconciliation loop and the Discord projections, and defines the single
  store interface. It imports domain, ports, riot, and the pure Discord
  renderers; never sqlite or httpadmin. No SQL, no discordgo.
- **`internal/discord`** — the discordgo adapter: dispatcher, REST, command
  definitions, and the pure board/menu renderers.
- **`internal/riot`**, **`internal/httpadmin`**, **`internal/importer`**,
  **`internal/config`** — the Riot client, the admin HTTP surface, the legacy
  importer, and configuration.
- **`cmd/ddbm`** is the composition root; **`cmd/ddbm-import`** is the cutover
  tool.

New rules go in `internal/domain` when they are pure and in `internal/app`
otherwise. Never put logic in the discordgo or HTTP adapters.

### Domain rules worth knowing

- **Vanity tokens are minted on give** — the sender is never debited. Limits are
  hardcoded in `domain.VanityType.Limit`.
- **The economy day resets at `DAILY_RESET_HOUR` (09:00 UTC by default)**;
  weekly windows start Monday at the same hour. Always use
  `domain.WindowStart`. Read the hour from the store (`Store.ResetHour`) so the
  service and the windows it writes cannot drift. The legacy Elixir app used
  11:00 UTC.
- **The coin ledger is append-only**, enforced by SQLite triggers. Balances are
  a cached column that only moves inside the same transaction as its ledger
  row, and `coin_accounts.balance` has a non-negative check.
- **Idempotency is structural**: `UNIQUE(request_key)` on the ledger and
  `UNIQUE(guild_id,reason,ref)` mean a retried interaction cannot double-pay.
  Give every write a deterministic request key.
- **Nobody confirms their own resolution.** A market goes
  open → locked → pending_confirmation → resolved, and the confirmer must
  differ from the resolver. The Riot poller uses two distinct actors (`riot`
  resolves, `system` confirms) so the rule still holds.
- **Discord IDs are strings** everywhere.
- **A custom ID is user-supplied data.** Every board and menu carries a nonce
  generated once and stored; a button whose nonce does not match is inert. A
  role toggle additionally checks the role is actually on that menu.
- **Betting records only count markets the Riot poller resolved by itself** —
  never props, never admin resolutions.

## Setup and environment

Toolchain from [mise](https://mise.jdx.dev) (`direnv allow`, or `mise install`).
`nix develop` also gives a Go shell. Local secrets live in `.env`
(see `.env.example`); production values come from sops-encrypted secrets in
`~/homelab`.

`DISCORD_BOT_TOKEN` is required even with the gateway disabled: admin
authorization checks guild membership through the bot REST API, and the process
refuses to start without it.

**The bot connects to the real guild whenever `DISCORD_GATEWAY_ENABLED=true`.** Be
deliberate about anything that posts to the guild. Never run two processes
against one Discord application ID: command registration is a bulk overwrite, so
whichever starts last wipes the other's slash commands.

Full configuration reference: `docs/operations.md`.

## Commands

```bash
mise run dev              # bot + admin UI on :8080
mise run check            # gofmt, go vet, go test — run before finishing any task
mise run test             # tests only
mise run import           # legacy Elixir database importer (see docs)
mise run build            # Nix image build + podman load/tag
mise run publish          # build, then push :latest to Forgejo

go test ./internal/app/           # one package
go test ./... -run TestName       # one test
go test -race ./...               # the concurrency paths
```

`gofmt -l .` must be empty and `go vet ./...` must be clean before finishing.

## Deploy

Prod runs as a **podman container on the `tinyminiserver` homelab host**,
defined in `~/homelab/machines/tinyminiserver/stacks/apps.nix`
(image `forgejo.internal.smnth.net/smnth/ddbm:latest`, data volume
`/home/smnth/stacks/ddbm/data:/data`). Two repos, two steps:

1. **Build + push** (from here): `mise run publish`
2. **Activate** (from `~/homelab`): `bash scripts/deploy.sh tinyminiserver switch`

Prod secrets are sops-encrypted in `~/homelab`: declared in
`machines/tinyminiserver/configuration.nix` (the `sops.secrets` list, `ddbm/…`
keys) and wired in via `.fromFile` in `apps.nix`. Adding a prod env var means
editing **both** places and encrypting a value into
`secrets/tinyminiserver.yaml` — the host build fails if `apps.nix` references an
undeclared secret.

Migrations run automatically at startup; there is no separate migrate step.

## Go conventions

- Errors wrap with `%w` and are matched with `errors.Is`. Store sentinels live
  in the domain package (`domain.ErrNotFound`); Discord lookup failures use
  `ports.ErrNotFound`.
- Money and market writes go through `Store.WithImmediateTx` so the balance
  check and the ledger row share one transaction.
- **Never hold an open `*sql.Rows` across a write.** Drain the cursor into a
  slice first; SQLite returns `SQLITE_BUSY` otherwise. This has bitten this
  codebase twice.
- No `time.Now()` in the application layer — take `ports.Clock` so tests can
  control it.
- Comments explain *why*. Do not narrate what the next line does.
- Table-driven tests are fine, but prefer a named test per behaviour: the name
  is the specification.

## Discord conventions

- The dispatcher acknowledges **every** interaction before any work runs
  (Discord's deadline is 3 seconds). Application code then edits that deferred
  response — so a handler's "reply" is always an edit.
- Opening a modal *is* the response; the eventual modal submit is what reaches
  the application.
- A message the bot owns is reconciled, never fire-and-forget: store its ID,
  compare revisions, and let the loop repair it. Failures back off (30s doubling
  to 30m); a message Discord no longer has is reposted rather than edited
  forever.
- Buttons pack five per action row, five rows per message.
- Optional features (League, alert and record roles) must be **inert when their
  configuration is absent**, not broken.

## Testing

- The store, the domain, and the whole application layer are tested without a
  network. `internal/app` drives a fake `ports.Discord`; only
  `internal/riot` and `internal/httpadmin` use `httptest`.
- The money paths — rate limits, ledger math, payout calculation, day
  boundaries, refunds — must have tests, and so must every new idempotency key.
- Test names state the behaviour ("TestARoleNotOnTheMenuCannotBeGranted"), not
  the function under test.
