#!/usr/bin/env bash
# Build the ddbm container image and push it to the Forgejo registry.
#
# Run this before deploying the ddbm container for the first time,
# or whenever the app is updated.

set -euo pipefail

REGISTRY="forgejo.internal.smnth.net"
IMAGE="$REGISTRY/smnth/ddbm:latest"

echo "==> Building ddbm image"
nix build ".#dockerImage" -o /tmp/ddbm-image

echo "==> Loading image into Podman"
podman load < /tmp/ddbm-image

echo "==> Tagging as $IMAGE"
podman tag localhost/ddbm:latest "$IMAGE"

echo "==> Logging in to $REGISTRY"
podman login "$REGISTRY"

echo "==> Pushing"
podman push "$IMAGE"

echo "==> Done. Image available at $IMAGE"
