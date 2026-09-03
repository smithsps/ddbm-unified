# DDBM

Discord community bot for a friend group: vanity tokens, a coin economy, League
match betting resolved from the Riot API, self-service role menus, and a small
web admin surface behind Discord OAuth.

Go, SQLite, and [discordgo](https://github.com/bwmarrin/discordgo). One binary
serves the bot, the reconciliation loop, and the admin UI.

## Development

Toolchain comes from [mise](https://mise.jdx.dev) (`direnv allow`, or
`mise install`). A Nix dev shell is also available via `nix develop`.

```bash
cp .env.example .env    # then fill it in
mise run go-run         # bot + admin UI on :8080
mise run go-check       # gofmt, go vet, go test
```

The bot connects to the real guild whenever `GO_GATEWAY_ENABLED=true` and a
token is set, so be deliberate about anything that posts to the guild.

## Deploy

Prod runs as a podman container on the `tinyminiserver` homelab host.
`mise run publish` builds the image with Nix and pushes it to the Forgejo
registry; `bash scripts/deploy.sh tinyminiserver switch` from `~/homelab` then
activates it. See [docs/go-operations.md](docs/go-operations.md) for
configuration, the access model, and the League integration.

## Migrating from the Elixir app

This repository previously held a Phoenix umbrella app. `cmd/ddbm-import`
copies a legacy Elixir database into the Go schema; the Elixir tree itself
lives in git history.
