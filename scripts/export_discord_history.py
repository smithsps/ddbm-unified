#!/usr/bin/env python3
"""
Dump full Discord chat history for the DDBM guild to standardized JSONL.

Uses the existing bot token (DISCORD_TOKEN / DISCORD_GUILD_ID from .env) to
walk every text channel and thread the bot can see, paginating message
history via the Discord REST API, and writes one JSON object per message.

Usage:
    python3 scripts/export_discord_history.py [--output FILE] [--channels ID,ID,...]

Requires only the Python 3 standard library.
"""

import argparse
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request

API_BASE = "https://discord.com/api/v10"
USER_AGENT = "DiscordBot (ddbm-history-export, 1.0)"

# Channel types that can contain messages.
MESSAGEABLE_TYPES = {0, 5, 10, 11, 12}  # text, announcement, and thread types
THREAD_TYPES = {10, 11, 12}


def load_env(path):
    env = {}
    if not os.path.exists(path):
        return env
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            key, _, value = line.partition("=")
            env[key.strip()] = value.strip().strip('"').strip("'")
    return env


def api_request(path, token, params=None):
    url = f"{API_BASE}{path}"
    if params:
        query = "&".join(f"{k}={v}" for k, v in params.items() if v is not None)
        if query:
            url = f"{url}?{query}"

    req = urllib.request.Request(
        url,
        headers={
            "Authorization": f"Bot {token}",
            "User-Agent": USER_AGENT,
        },
    )

    while True:
        try:
            with urllib.request.urlopen(req) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            if e.code == 429:
                body = json.loads(e.read().decode("utf-8"))
                retry_after = float(body.get("retry_after", 1))
                print(f"  rate limited, sleeping {retry_after:.1f}s", file=sys.stderr)
                time.sleep(retry_after)
                continue
            if e.code == 403:
                print(f"  skipping {path}: 403 forbidden (no channel access)", file=sys.stderr)
                return None
            if e.code == 404:
                return None
            raise


def fetch_channels(guild_id, token):
    channels = api_request(f"/guilds/{guild_id}/channels", token) or []
    return [c for c in channels if c.get("type") in MESSAGEABLE_TYPES]


def fetch_threads(guild_id, channel_id, token):
    """Active + archived public threads for one channel."""
    threads = []

    active = api_request(f"/guilds/{guild_id}/threads/active", token)
    if active:
        threads.extend(t for t in active.get("threads", []) if t.get("parent_id") == channel_id)

    before = None
    while True:
        page = api_request(
            f"/channels/{channel_id}/threads/archived/public",
            token,
            params={"before": before, "limit": 100},
        )
        if not page or not page.get("threads"):
            break
        threads.extend(page["threads"])
        if not page.get("has_more"):
            break
        before = page["threads"][-1]["thread_metadata"]["archive_timestamp"]

    return threads


def normalize_message(msg, channel_id, channel_name):
    reply_to = None
    ref = msg.get("message_reference")
    if ref:
        reply_to = ref.get("message_id")

    return {
        "message_id": msg["id"],
        "channel_id": channel_id,
        "channel_name": channel_name,
        "timestamp": msg.get("timestamp"),
        "edited_timestamp": msg.get("edited_timestamp"),
        "author_id": msg.get("author", {}).get("id"),
        "author_username": msg.get("author", {}).get("username"),
        "content": msg.get("content", ""),
        "attachments": [a.get("url") for a in msg.get("attachments", [])],
        "embed_count": len(msg.get("embeds", [])),
        "reactions": [
            {"emoji": r.get("emoji", {}).get("name"), "count": r.get("count")}
            for r in msg.get("reactions", [])
        ],
        "reply_to_message_id": reply_to,
    }


def dump_channel_messages(channel_id, channel_name, token, out_f):
    before = None
    count = 0
    while True:
        batch = api_request(
            f"/channels/{channel_id}/messages",
            token,
            params={"limit": 100, "before": before},
        )
        if batch is None or not batch:
            break

        for msg in batch:
            out_f.write(json.dumps(normalize_message(msg, channel_id, channel_name)) + "\n")
        count += len(batch)

        before = batch[-1]["id"]
        if len(batch) < 100:
            break

    return count


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", default="discord_history.jsonl", help="Output JSONL path")
    parser.add_argument("--channels", help="Comma-separated channel IDs to limit export to")
    parser.add_argument("--no-threads", action="store_true", help="Skip threads")
    parser.add_argument("--env-file", default=".env", help="Path to .env (default: ./.env)")
    args = parser.parse_args()

    env = load_env(args.env_file)
    token = os.environ.get("DISCORD_TOKEN") or env.get("DISCORD_TOKEN")
    guild_id = os.environ.get("DISCORD_GUILD_ID") or env.get("DISCORD_GUILD_ID")

    if not token or not guild_id:
        print("Missing DISCORD_TOKEN / DISCORD_GUILD_ID (checked env and .env)", file=sys.stderr)
        sys.exit(1)

    channels = fetch_channels(guild_id, token)
    if args.channels:
        wanted = set(args.channels.split(","))
        channels = [c for c in channels if c["id"] in wanted]

    targets = []
    for c in channels:
        if c["type"] in THREAD_TYPES:
            targets.append((c["id"], c.get("name", c["id"])))
            continue
        targets.append((c["id"], c.get("name", c["id"])))
        if not args.no_threads:
            for t in fetch_threads(guild_id, c["id"], token):
                targets.append((t["id"], f"{c.get('name', c['id'])}/{t.get('name', t['id'])}"))

    total = 0
    with open(args.output, "w", encoding="utf-8") as out_f:
        for channel_id, name in targets:
            print(f"Exporting #{name} ({channel_id})...", file=sys.stderr)
            n = dump_channel_messages(channel_id, name, token, out_f)
            print(f"  {n} messages", file=sys.stderr)
            total += n

    print(f"Done. {total} messages from {len(targets)} channels/threads -> {args.output}", file=sys.stderr)


if __name__ == "__main__":
    main()
