# Plan: match types (league / prop) with per-match side labels

The working tree already contains uncommitted work (payout rework, admin force-resolve, champions). Build on top; do not revert anything. Run `mix precommit` at the end; it must be fully green.

## Goal

Match creation currently funnels through one `/bet open` command with a pile of optional fields (`title`, `subject`, `auto_resolve`) whose invalid combinations only surface as errors. Split matches into two explicit **types**:

- **`league`** — "bet on X's next game". Requires a subject with an enabled Riot link; auto-resolution is implied (not a flag); title auto-generated when omitted. Sides are always **WIN / LOSE**.
- **`prop`** — a one-off bet. Title + lock time only; no tracking. Sides display as **YES / NO** by default, or two custom labels chosen at creation (e.g. "Simon" / "Vougz").

Internally nothing about the money path changes: bets keep `side: "win" | "lose"`, `compute_payouts`, ledger, and resolution logic are untouched. Labels are pure display — but display must be *thorough*: any surface that shows a raw WIN/LOSE for a labeled prop is a bug, because a resolver could mis-map the outcome.

## 1. Migration + schema

New migration `apps/ddbm/priv/repo/migrations/<timestamp>_add_match_types.exs`:

```elixir
alter table(:matches) do
  add :type, :string, null: false, default: "prop"
  add :option_win_label, :string
  add :option_lose_label, :string
end

execute(
  "UPDATE matches SET type = 'league' WHERE auto = 1 OR subject_puuid IS NOT NULL OR auto_status IS NOT NULL",
  ""
)
```

Backfill rationale: anything that was ever Riot-tracked is a league match; every other legacy match becomes a prop with **nil labels**. Nil labels must render as WIN/LOSE (legacy behavior), so no label backfill is needed.

`apps/ddbm/lib/ddbm/betting/match.ex`:

- Add `field :type, :string, default: "prop"`, `field :option_win_label, :string`, `field :option_lose_label, :string`.
- Add `@types ~w(league prop)` + `def types`, `validate_inclusion(:type, @types)` in `create_changeset`, and cast the three new fields there.
- Add `validate_length` on both labels, `min: 1, max: 20` (they end up on Discord buttons and embed field names).

## 2. Single source of truth for labels — `apps/ddbm/lib/ddbm/betting.ex`

```elixir
@doc "Display label for a side of this match (falls back to WIN/LOSE)."
def side_label(%Match{} = match, "win"), do: match.option_win_label || "WIN"
def side_label(%Match{} = match, "lose"), do: match.option_lose_label || "LOSE"
```

Every caller below uses this — never `String.upcase(side)` / `String.upcase(match.outcome)` for user-facing text again. League matches keep nil labels forever (WIN/LOSE); new props get labels written at creation ("YES"/"NO" unless overridden), so `side_label` needs no type awareness.

## 3. `open_match` by type — `apps/ddbm/lib/ddbm/betting.ex` (~line 194)

`open_match/1` gains a required-ish `:type` attr (default `"prop"` if absent, so nothing crashes mid-migration) and two optional label attrs `:option_win_label` / `:option_lose_label`. The `:track_result` attr is **removed** — tracking is now implied by type. Behavior per type:

**`type: "league"`**
- Runs the existing `tracking_attrs` validations unconditionally (Riot available, subject present, enabled link, non-empty accounts) — reuse the current `%{track_result: true}` clause body, keyed off type instead.
- Uses the existing tracked lock-deadline logic (`match_locks_in` with `tracked?: true`).
- Title: when `attrs[:title]` is nil/blank, generate `"#{name}'s next game"` where `name = Ddbm.Discord.get_display_name(subject_id, guild_id) || "User #{subject_id}"`.
- Custom labels are rejected: `{:error, :labels_not_allowed}` if either label attr is present. League is always WIN/LOSE (auto-resolution literally means "the subject won").

**`type: "prop"`**
- No tracking, ever (`auto_status: nil`); untracked lock logic (the existing default branch).
- Title required (already enforced by the changeset).
- Optional `subject_discord_id` stays supported (drives the existing `subject_must_bet_win` rule).
- Labels: both-or-neither — one without the other is `{:error, :invalid_labels}`. Trim them; equal labels (case-insensitive) are also `{:error, :invalid_labels}`. When absent, default to `"YES"` / `"NO"`.

Any other `:type` value → `{:error, :invalid_type}`.

Also update `subject_must_bet_win`'s consumer copy (section 5/6) — with custom labels "bet on yourself to win" should name the label.

### Riot worker

`apps/ddbm/lib/ddbm/workers/riot_betting_worker.ex` `open_discovered_game` inserts matches directly via changeset — add `type: "league"` to those attrs (grep for where `auto: true` is set).

## 4. Discord command definitions — `apps/ddbm_discord/lib/ddbm_discord/commands.ex`

Replace the `open` subcommand (~line 44) with two:

```elixir
%{
  type: 1,
  name: "league",
  description: "Open an auto-resolved wager on someone's next League game.",
  options: [
    %{type: 6, name: "subject", description: "Whose game is this?", required: true},
    %{type: 4, name: "locks_in",
      description: "Minutes until lock (default and max 5).", required: false},
    %{type: 3, name: "title", description: "Custom title (optional).", required: false}
  ]
},
%{
  type: 1,
  name: "prop",
  description: "Open a one-off wager (YES/NO or two custom options).",
  options: [
    %{type: 3, name: "title", description: "What's being wagered on?", required: true},
    %{type: 4, name: "locks_in", description: "Minutes until lock.", required: false},
    %{type: 3, name: "option_yes", description: "Label for the first option (default YES).", required: false},
    %{type: 3, name: "option_no", description: "Label for the second option (default NO).", required: false},
    %{type: 6, name: "subject",
      description: "Optional: who this is about (they can only back themselves).", required: false}
  ]
}
```

Keep `place` and `resolve` with the static win/lose `side_choices()` — Discord registers choices globally at sync time, so per-match labels are impossible there. Buttons (the primary flow) get real labels; the slash fallback keeps raw win/lose and the replies echo the label so the mapping is visible.

`CommandSyncer` picks the definition up automatically; no changes there.

## 5. Discord command handlers — `apps/ddbm_discord/lib/ddbm_discord/commands/bet.ex`

- `execute/1`: route `"league"` and `"prop"` subcommands (drop `"open"`).
- New `league/1` handler: build attrs `%{type: "league", guild_id:, created_by:, subject_discord_id: (required opt), locks_in_minutes:, title: optional}` → `Betting.open_match`. Success reply: `"🎲 Opened match ##{id}: **#{match.title}**..."` (use the stored title — it may be generated).
- New `prop/1` handler: attrs `%{type: "prop", title:, locks_in_minutes:, option_win_label: option_yes, option_lose_label: option_no, subject_discord_id: optional}`.
- `place/1` reply and the modal-submit reply in `bet_interactions.ex` (`"Bet **#{amount}** on **#{String.upcase(side)}**"`): use `Betting.side_label(match, side)`.
- `resolve/1` replies: wherever the outcome is echoed, use the label.
- `mine/1`: bet lines showing the side use the label (needs the match — check what `mine` already loads).
- `error_message/1`: add
  - `:invalid_type` → "Unknown match type."
  - `:invalid_labels` → "Provide two different option labels (or neither)."
  - `:labels_not_allowed` → "League matches are always WIN/LOSE."
  - Reword `:subject_must_bet_win` → "The subject can only back themselves (the first option)."

## 6. Discord embed + board

`apps/ddbm_discord/lib/ddbm_discord/match_embed.ex`:

- `side_label/2` (lines 218–219) currently hardcodes `"✅ WIN"` / `"❌ LOSE"` — change to `"✅ #{Betting.side_label(match, "win")}"` etc. The winner banner (line 216, `"🏆 #{String.upcase(side)} • WINNER"`) likewise uses the label. Keep the ✅/❌ prefixes for both types: they're the stable visual mapping to the buttons.
- Buttons (lines 56–59): `"✅ Bet #{Betting.side_label(match, "win")}"` / `"❌ Bet #{...lose...}"`. Custom IDs stay `bet:<id>:win|lose`.
- `amount_modal/3` (line 83): the modal is built from `match_id` + `side` only — it doesn't have the match. Fetch labels via `Betting.get_match(match_id)` in the caller (`bet_interactions.ex` already has the interaction context) or pass the label into `amount_modal`; pick whichever is cleaner, but the modal title must show the label, not WIN/LOSE.

`apps/ddbm_discord/lib/ddbm_discord/match_board.ex`:

- `results_message/1` (line 148–151): `"resolved: **#{String.upcase(match.outcome)}**"` → the label. Also check the per-winner lines in that function for raw side words.

## 7. Web

`apps/ddbm_web/lib/ddbm_web/live/betting_live.ex`:

- The bet form's side `<select>` (lines 112–114) hardcodes WIN/LOSE. The form already has a `match_id` select; make the side options reflect the *currently selected* match: add `phx-change` on the form (if not present) so changing the match re-renders, and compute the selected match's labels from `@form.params["match_id"]` against `@open_matches` (decorate each open match with `win_label` / `lose_label` via `Betting.side_label`). Fallback WIN/LOSE when nothing is selected.
- Flash `"Bet placed: #{amount} on #{String.upcase(side)}"` (line 53) → label.
- "Your bet" line (line 188) and any history/side summaries showing `String.upcase(side)` → label.
- Match cards: for resolved matches, show the winning *label*.
- Error copy line 362 `"Pick win or lose."` → "Pick one of the two options."

`apps/ddbm_web/lib/ddbm_web/live/admin_betting_live.ex`:

- **Create form**: add a type select (`League` / `Prop`, default Prop). Drive visible fields off the selected type with a `phx-change` on the form:
  - League → Subject Discord ID (required), locks_in, optional title.
  - Prop → Question (required), locks_in, optional "Option A" / "Option B" label inputs.
  Pass `type` (+ labels for props) through to `Betting.open_match`. Surface the new error reasons in `error_message/1` (`:invalid_type`, `:invalid_labels`, `:labels_not_allowed`, plus friendly copy for the league link errors that were previously bot-only: `:subject_not_linked`, `:subject_has_no_puuids`, `:riot_unavailable`, `:tracking_requires_subject`, `:tracked_lock_too_late`).
- `decorate/2`: add `win_label` / `lose_label` via `Betting.side_label`.
- Resolve buttons: `"Resolve WIN"` → `"Resolve #{match.win_label}"` (same for lose), and the `data-confirm` texts name the label. The WIN/LOSE totals row (`✅ WIN: ...`) uses labels too.
- `status/1` `"Resolved WIN"` / `"Pending WIN confirmation"` → labels (needs the match's labels — `status` receives the raw match, so `Betting.side_label(match, match.outcome)` works directly).

## 8. Tests

Context (`apps/ddbm/test/ddbm/betting_test.exs`):
1. `open_match` type `"league"`: without subject → `{:error, :tracking_requires_subject}`; with unlinked subject → `{:error, :subject_not_linked}`; with linked subject → match has `type: "league"`, `auto_status: "searching"`, nil labels, generated title when none given.
2. League with labels → `{:error, :labels_not_allowed}`.
3. Prop defaults: labels `"YES"`/`"NO"`, `auto_status: nil`.
4. Prop custom labels persist; one label only → `{:error, :invalid_labels}`; identical labels → `{:error, :invalid_labels}`; label > 20 chars → changeset error.
5. Bad type → `{:error, :invalid_type}`.
6. `side_label/2`: nil labels → WIN/LOSE; custom labels returned.
7. Update existing `open_match` tests that pass `track_result: true` to use `type: "league"`.

Worker test: assert the discovered auto-match has `type: "league"`.

Embed (`apps/ddbm_discord/test/.../match_embed_test.exs`): a prop with labels "Simon"/"Vougz" renders buttons `"✅ Bet Simon"` / `"❌ Bet Vougz"` and matching field names; a league match still renders WIN/LOSE. Board test: results message for a labeled prop announces the label, never "WIN".

Web (`betting_live_test.exs`, `admin_betting_live_test.exs`): side select shows the selected match's labels; admin create form opens a prop with custom labels and a league match (linked subject fixture exists in betting_test — reuse the pattern); resolve button text carries the label.

## Out of scope

- Per-match choices in `/bet place` / `/bet resolve` slash options (Discord can't do it) — buttons already cover it.
- Champions in the Discord embed; more than two outcomes; changing labels after creation.

## Verification

1. `mix precommit` fully green.
2. `mix ecto.migrate` on the dev DB; spot-check `SELECT type, COUNT(*) FROM matches GROUP BY type` looks sane (previously tracked matches are `league`).
3. Manual if convenient: `/bet prop title:"1v1?" option_yes:Simon option_no:Vougz` → embed buttons show the names; resolve from admin panel shows "Resolve Simon".
