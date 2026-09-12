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
mise run dev         # bot + admin UI on :8080
mise run check       # gofmt, go vet, go test
```

The bot connects to the real guild whenever `DISCORD_GATEWAY_ENABLED=true` and a
token is set, so be deliberate about anything that posts to the guild.

## Deploy

Prod runs as a podman container on the `tinyminiserver` homelab host.
Publish the image, then use the homelab deploy script to update the personal
containers on `tinyminiserver`:

```bash
mise run publish
cd ~/homelab
bash scripts/deploy.sh tinyminiserver switch
```

The first command builds the image with Nix and pushes it to the Forgejo
registry; the second applies the refreshed container configuration. See
[docs/operations.md](docs/operations.md) for
configuration, the access model, and the League integration.

## Migrating from the Elixir app

This repository previously held a Phoenix umbrella app. `cmd/ddbm-import`
copies a legacy Elixir database into the Go schema; the Elixir tree itself
lives in git history.
