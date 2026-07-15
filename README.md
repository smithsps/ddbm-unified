# DDBM - Discord Database Management

Phoenix umbrella app with Discord bot integration.

## Development

```bash
mix setup
mix phx.server
```

## Deploy

Prod runs as a podman container on the `tinyminiserver` homelab host. See the
**Deploy** section in [CLAUDE.md](CLAUDE.md): `mise run publish` to build +
push the image, then `bash scripts/deploy.sh tinyminiserver switch` from `~/homelab`.
