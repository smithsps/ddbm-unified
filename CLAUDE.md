# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this is

DDBM is a Discord community app for a friend group: members earn and gift **vanity tokens** (carry/leader/streamer/toxic), the bot tracks who is streaming, and a **coin economy with match betting** lets members wager on League games (auto-resolved via the Riot API) and one-off prop bets. Users log in to the web UI with Discord OAuth; a Nostrum bot handles slash commands and gateway events in the guild.

## Architecture

Phoenix 1.8 umbrella, SQLite (`ecto_sqlite3`), Bandit HTTP server, Oban (`Oban.Engines.Lite`) for jobs.

- **`apps/ddbm`** — all business logic and schemas. Contexts: `Ddbm.Accounts` (OAuth users), `Ddbm.Tokens` (vanity token ledger + rate limits), `Ddbm.Discord` (member cache, stream sessions). Oban workers in `lib/ddbm/workers/`. `Ddbm.Repo` lives here.
- **`apps/ddbm_web`** — LiveViews (`dashboard`, `leaderboard`, `log`, `give`, `admin`), Ueberauth Discord OAuth (`AuthController`), auth plugs + `DdbmWeb.UserAuth` on_mount hooks.
- **`apps/ddbm_discord`** — Nostrum bot. `Consumer` handles gateway events (interactions, member updates, presence/stream tracking), `CommandSyncer` registers slash commands, command modules in `lib/ddbm_discord/commands/`.

New context modules and schemas go in `ddbm`; both other apps depend on it and must share logic through it (never duplicate rules in web/bot layers).

### Domain rules worth knowing

- **Vanity tokens are minted on give** — the sender is never debited. Balances are computed by summing the append-only `transactions` table. Token types and their daily/weekly give-limits are hardcoded in `Ddbm.Tokens.Token`.
- **The economy "day" resets at 11:00 UTC** (3 AM PST, fixed, ignores DST — intentional). Always use `Ddbm.Tokens.beginning_of_day/1` / `beginning_of_week/1` for day-boundary logic; never `Date.utc_today/0`.
- **Discord IDs are stored as strings** in every schema (`user_id`, `discord_id`, `guild_id`). Nostrum hands you integers — convert with `to_string/1` at the context boundary.
- Member display names/avatars come from `Ddbm.Discord.MemberCache` (ETS, DB fallback); a weekly Oban cron re-syncs guild members.
- Presence-based stream tracking: gateway activity maps only contain keys Discord sent — use `Map.get/2`, never dot-access, for optional activity fields.
- Admin = Discord ID present in the `ADMIN_DISCORD_IDS` CSV (`Application.get_env(:ddbm_web, :admin_discord_ids)`).

## Setup and environment

Secrets load from `.env` at the repo root via **dotenvy** in `config/runtime.exs` (dev/test only). In prod the container reads real env vars, injected from sops-encrypted secrets in `~/homelab` (see Deploy below). Gotcha: dotenvy crashes on any line without `=` — a malformed `.env` prevents the app from booting at all.

Required variables: `DISCORD_TOKEN`, `DISCORD_APP_ID`, `DISCORD_GUILD_ID`, `DISCORD_BOT_CHANNEL`, `DISCORD_OAUTH_CLIENT_ID`, `DISCORD_OAUTH_CLIENT_SECRET`, `SECRET_KEY_BASE`, `ADMIN_DISCORD_IDS`; prod also needs `DATABASE_PATH`. Betting adds `DISCORD_BETTING_CHANNEL`, `RIOT_API_KEY`, and optional `RIOT_BETTING_QUEUES` / `RIOT_AUTO_WATCH_LIMIT`.

The bot connects to the real guild whenever `DISCORD_TOKEN` is set (`config :ddbm_discord, start_bot` in `runtime.exs`) — including from `mix phx.server` in dev. Be deliberate about anything that sends messages to the guild.

### Nix

Builds are reproducible via Nix; `deps.nix` is auto-generated (`deps_nix` package, wired into the `mix deps.get` alias). `flake.nix` injects Nix-provided `tailwindcss`/`esbuild` binaries into the Mix dep directories so builds never download binaries. Use `direnv allow` or `nix develop` for the dev shell. After updating Mix deps, `deps.nix` regenerates automatically — don't edit it by hand.

## Commands

```bash
mix setup                 # install deps, create+migrate+seed DB, build assets
mix phx.server            # dev server (also starts the Discord bot if DISCORD_TOKEN set)
mix test                  # all tests
mix test path/to/test.exs # one file
mix test --failed         # re-run failures
mix precommit             # compile --warnings-as-errors, format, test — run before finishing any task
mix ecto.migrate
mix ecto.reset            # drop, create, migrate, seed
mix assets.build          # dev CSS/JS
MIX_ENV=prod mix release  # self-contained release + tarball in _build/prod/
```

The standard cross-repo verbs are wrapped as **mise** tasks (`mise tasks` to list):
`mise run setup` / `dev` / `test` / `check` (= `mix precommit`) / `build` / `publish`.
`build`/`publish` wrap the Nix image build + Podman push. Use `mix` directly for
anything finer-grained (`mix test --failed`, `mix ecto.reset`, …).

## Deploy

Prod runs as a **podman container on the `tinyminiserver` homelab host**, defined in
`~/homelab/machines/tinyminiserver/stacks/apps.nix` (image
`forgejo.internal.smnth.net/smnth/ddbm:latest`, data volume `/home/smnth/stacks/ddbm/data:/data`).
Two repos, two steps:

1. **Build + push the image** (from `~/ddbm-unified`): `mise run publish`
   — `nix build .#dockerImage`, then `podman load`/`tag`/`push` to the Forgejo registry.
2. **Activate the host** (from `~/homelab`): `bash scripts/deploy.sh tinyminiserver switch`
   — `nixos-rebuild switch` on the target, which pulls the new `:latest` image.

Prod secrets are **sops-encrypted in `~/homelab`**: declared in
`machines/tinyminiserver/configuration.nix` (the `sops.secrets` list, `ddbm/...` keys)
and wired into the container via `.fromFile` in `apps.nix`. Adding a new prod env var
means adding the key in **both** places and encrypting a value into
`secrets/tinyminiserver.yaml` — the host build fails if `apps.nix` references an
undeclared secret.

Migrations run inside the container: `podman exec ddbm bin/ddbm eval "Ddbm.Release.migrate()"`.

## Elixir conventions

- HTTP requests: use `Req` (already a dep) — never HTTPoison/Tesla/httpc.
- Lists have no index access: `Enum.at(list, i)`, never `list[i]`.
- Structs have no Access behaviour: `my_struct.field`, and `Ecto.Changeset.get_field(changeset, :field)` for changesets — never `changeset[:field]`.
- Bind block results: `socket = if connected?(socket), do: ...` — rebinding inside `if`/`case` does nothing.
- `if/else` only — no `else if`; use `cond` or `case`.
- Predicates end in `?` and never start with `is_` (reserve `is_` for guards).
- Never `String.to_atom/1` on user input; one module per file; OTP primitives (`DynamicSupervisor`, `Registry`) need `name:` in the child spec.
- Concurrent enumeration: `Task.async_stream(coll, fun, timeout: :infinity)`.
- Money/ledger writes go through `Ecto.Multi` with the balance check inside the same transaction.

## Phoenix / LiveView conventions

- Every LiveView template begins with `<Layouts.app flash={@flash} current_user={@current_user}>` wrapping all content. `<.flash_group>` only exists in `layouts.ex`.
- Icons: `<.icon name="hero-x-mark" />`; form inputs: `<.input field={@form[:field]} />` from `core_components.ex`.
- Forms: assign `to_form/2` in the LiveView and drive templates from `@form[:field]`. Never pass or access changesets in templates.
- Collections: LiveView streams (`stream/3`, parent element with `id` + `phx-update="stream"`, child ids from the stream). Streams aren't enumerable — to filter, refetch and re-stream with `reset: true`; track counts/empty states in separate assigns.
- Navigation: `<.link navigate={...}>` / `push_navigate` (and `patch` variants). `live_redirect`/`live_patch` are deprecated.
- HEEx: `{...}` for attribute interpolation and simple values; `<%= ... %>` for block constructs in tag bodies; class attrs use list syntax `class={["base", @flag && "extra"]}`; comments are `<%!-- --%>`; literal `{`/`}` in text need `phx-no-curly-interpolation`; loops via `:for` or `<%= for ... do %>`, never `Enum.each`.
- `phx-hook` elements managing their own DOM need `phx-update="ignore"`. No inline `<script>` tags — JS lives in `assets/js/`.
- Router: `scope` blocks already alias (e.g. `DdbmWeb`) — never re-alias or double-prefix. Authenticated LiveViews go in the `live_session :authenticated` block with the `UserAuth` on_mount hook.
- Avoid LiveComponents without a strong reason. LiveViews are named `*Live`.
- Ecto: preload associations used in templates; programmatically-set fields (`user_id`, etc.) are set explicitly, never in `cast`; schema fields use `:string` even for text columns.

## Tailwind CSS v4 + daisyUI

- v4 syntax: `@import "tailwindcss"` with `@source` directives in `app.css` — no `tailwind.config.js`. Never `@apply`.
- Theme through daisyUI semantic classes (`bg-base-100`, `text-base-content`, `bg-primary`, …) so both themes work; themes are mapped in `root.html.heex` (`nord` light / `sunset` dark). Match the look of existing LiveViews.
- Vendor JS/CSS is imported into `app.js`/`app.css` — no external script/link tags.

## Testing

- `Phoenix.LiveViewTest` + `LazyHTML`; drive forms with `render_change/2` / `render_submit/2`.
- Give key elements unique DOM ids in templates and select on those (`has_element?(view, "#give-form")`) — never assert on raw HTML or copy text.
- The money paths (token rate limits, ledger math, payout calculations, 11:00 UTC boundaries) must have context tests.
