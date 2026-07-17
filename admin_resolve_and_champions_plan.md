# Plan: admin force-resolve + champions on the betting page

Two independent features. The working tree already contains the uncommitted payout-rework changes — build on top; do not revert anything. Run `mix precommit` at the end; it must be fully green.

---

## Feature A: resolve from the admin panel without second-party confirmation

### Problem

`Betting.resolve_match/3` holds the resolution pending a second party whenever the resolver has a stake on the match (`resolver_has_stake?` branch), and `confirm_resolution/2` rejects the resolver confirming themselves (`:cannot_self_confirm`). An admin who bet on the match therefore can't settle it alone. The admin panel should bypass this: admin authority substitutes for the second party.

### A1. New context function — `apps/ddbm/lib/ddbm/betting.ex`

Add after `confirm_resolution/2` (~line 733). `alias Ddbm.Admin` already exists (line 15); `pay_out/4` is `pay_out(match, outcome, resolved_by, confirmed_by)`. Pass the actor as **both** resolver and confirmer so the audit fields record that one admin did both.

```elixir
@doc """
Resolves a match with `outcome` as an admin, paying out immediately. Unlike
`resolve_match/3` this never enters the pending-confirmation flow, even when
the admin has a stake on the match — admin authority substitutes for the
second party. Also usable to force-settle a match already pending
confirmation (state `locked` with a stored outcome; the given `outcome` wins).

Returns `{:ok, :resolved, match}` or `{:error, reason}`.
"""
def admin_resolve_match(%Match{} = match, outcome, actor) do
  actor = to_string(actor)

  cond do
    outcome not in ["win", "lose"] -> {:error, :invalid_outcome}
    not Admin.admin?(actor) -> {:error, :unauthorized}
    match.state not in ["open", "locked"] -> {:error, :not_resolvable}
    true -> pay_out(match, outcome, actor, actor)
  end
end
```

The in-transaction state re-guard inside `pay_out` keeps this race-safe against a concurrent resolve (same pattern as `system_resolve_match`).

### A2. Wire the admin panel — `apps/ddbm_web/lib/ddbm_web/live/admin_betting_live.ex`

1. `manage/3` (~line 85–86): point the two resolve actions at the new function:
   ```elixir
   defp manage(match, "resolve_win", actor), do: Betting.admin_resolve_match(match, "win", actor)
   defp manage(match, "resolve_lose", actor), do: Betting.admin_resolve_match(match, "lose", actor)
   ```
   (`"confirm"` stays as-is — still useful when someone else resolved.)
2. Template (~line 308–325): the two resolve buttons are hidden while pending confirmation (`:if={!match.pending_confirmation?}`). Remove that `:if` from both so an admin can force-settle a stuck pending match, and add a `data-confirm` to each since the click now pays out immediately, e.g. `data-confirm="Resolve WIN and pay out immediately? No second confirmation is required."`
3. `success_message` for `resolve_win`/`resolve_lose` (~line 186): change `"Outcome recorded."` → `"Outcome resolved and payouts completed."` (it can no longer end up pending).

The page is already admin-gated by `AdminAccess.require_admin`; the `Admin.admin?` check in the context is defense in depth (`Ddbm.Admin.admin?` reads the `:ddbm_web, :admin_discord_ids` CSV).

### A3. Tests

`apps/ddbm/test/ddbm/betting_test.exs` — the suite already manipulates config via `Application.put_env`; set/restore `:ddbm_web, :admin_discord_ids` in the relevant tests (see `apps/ddbm_web/test/ddbm_web/live/log_live_test.exs` setup for the pattern). Cases:

1. Admin **with a stake** calls `admin_resolve_match` → `{:ok, :resolved, _}` immediately, winners paid (contrast: `resolve_match` with the same setup returns `{:ok, :pending_confirmation, _}`).
2. Non-admin actor → `{:error, :unauthorized}` (even the match creator).
3. Force-settling a match already pending confirmation (resolve via `resolve_match` first, then `admin_resolve_match`) → pays out; verify a *different* outcome than the stored one wins.
4. Already-resolved match → `{:error, :not_resolvable}`; bad outcome → `{:error, :invalid_outcome}`.

`apps/ddbm_web/test/ddbm_web/live/admin_betting_live_test.exs`: update/extend so clicking Resolve WIN as an admin with a stake settles immediately (no pending state), and the resolve buttons are present while a match is pending confirmation.

---

## Feature B: show champions on the betting page

### Background

Auto-matches are discovered via the Riot spectator API. Each live participant already carries `champion_id` (`normalize_live_participant`, `apps/ddbm/lib/ddbm/riot/client.ex:162`), but it's dropped when subjects are built. Store it per match subject and display "Name (Champion)" on the web betting page.

### B1. Migration + schema

New migration `apps/ddbm/priv/repo/migrations/20260716120000_add_champion_to_match_subjects.exs`:

```elixir
alter table(:match_subjects) do
  add :champion_id, :integer
end
```

`apps/ddbm/lib/ddbm/betting/match_subject.ex`: add `field :champion_id, :integer` and include `:champion_id` in the `create_changeset` cast list (NOT in `validate_required` — legacy/manual subjects have none).

### B2. Capture it — `apps/ddbm/lib/ddbm/workers/riot_betting_worker.ex`

In `open_discovered_game/4` (~line 405), the `subjects` maps gain one key:

```elixir
champion_id: participant.champion_id
```

Nothing else: `Betting.insert_match_subjects` builds subjects via `MatchSubject.create_changeset`, so the new key flows through once cast.

### B3. Champion id → name: new module `apps/ddbm/lib/ddbm/riot/champions.ex`

`Ddbm.Riot.Champions` — lookup backed by Riot's public **Data Dragon** CDN (no API key). Requirements:

- `display_name(champion_id)` → `"Jinx"`; returns `"Champion #{id}"` when the mapping is unavailable or the id is unknown; `display_name(nil)` → `nil`. Lookups must never raise and never block a LiveView render on a slow fetch beyond the first attempt.
- Fetch with `Req` (CLAUDE.md: never HTTPoison/Tesla):
  1. `GET {base}/api/versions.json` → list; take the first element as the current version.
  2. `GET {base}/cdn/{version}/data/en_US/champion.json` → `body["data"]` is a map of champ slug → `%{"key" => "266", "name" => "Aatrox", ...}`. Build `%{266 => "Aatrox", ...}` (`String.to_integer(key)`).
- Cache the built map in `:persistent_term` with a fetched-at timestamp; refresh lazily when older than 24h. On fetch failure keep serving the stale map (or `%{}` if none) and back off ~5 minutes before retrying, so an offline dev box doesn't hammer the CDN on every render.
- Config: `Application.get_env(:ddbm, Ddbm.Riot.Champions, [])` with `base_url` (default `"https://ddragon.leagueoflegends.com"`) and `enabled` (default `true`). In `config/test.exs` set `enabled: false` so tests never touch the network (lookups then return the `"Champion <id>"` fallback).
- Keep the map-building step a pure public function (e.g. `build_mapping(versions_body, champion_body)` or similar) so it can be unit-tested without HTTP.

### B4. Display — `apps/ddbm_web/lib/ddbm_web/live/betting_live.ex`

`decorate/3` (~line 273) currently builds `subject_names` from `Betting.subject_discord_ids/1`. Replace with a helper that prefers the preloaded `match.subjects` structs (`list_matches` preloads `[:bets, :subjects]`):

- For each subject: name = `Discord.get_display_name(s.discord_user_id, guild_id) || s.display_name`; if `s.champion_id`, render `"#{name} (#{Champions.display_name(s.champion_id)})"`, else just the name. Join with `" & "`.
- When `match.subjects` is empty or `%Ecto.Association.NotLoaded{}`, fall back to the existing `subject_discord_ids` path (legacy matches).
- Keep `subject_names` returning `nil` when there are no subjects at all (the template branches on it).

Result on the card: `Subject: vougz (Jinx) · by simon-bot`.

Optionally apply the same treatment to the `subjects` string in `admin_betting_live.ex` `decorate/2` (~line 112) — cheap and consistent, but not required.

### B5. Tests

- `Champions`: unit-test the pure mapping builder (key→integer, name extraction) and the fallback (`display_name` with unknown id / disabled fetch → `"Champion 64"`, `nil` → `nil`).
- Subject flow: extend the existing riot worker / `open_auto_match` test (wherever subjects insertion is covered — grep `subjects:` in `apps/ddbm/test`) to include `champion_id` and assert it persists on `match.subjects`.
- `betting_live_test.exs`: a match whose subject has a `champion_id` renders the champion suffix (with test-env fetch disabled that's `"(Champion 64)"` — assert on that; it also proves the fallback path). A subject without `champion_id` renders the bare name.

### Out of scope

- Champions in the Discord embed (`match_embed.ex`) — possible follow-up, don't touch it now (the embed layout was just reworked).
- Storing all 10 game participants / full team comps — only tracked subjects get a champion.

---

## Verification

1. `mix precommit` fully green (runs migrations for test via the `test` alias).
2. `mix ecto.migrate` succeeds on the dev DB.
3. Manual sanity check if convenient: admin panel → resolve a match you have a bet on → settles in one click; betting page shows "Name (Champion)" for a fresh auto-match.
