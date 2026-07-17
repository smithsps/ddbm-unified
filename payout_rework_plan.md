# Payout rework: house top-up + capped pot split

Replace the current pari-mutuel payout model (`allowed_winnings = min(winning, losing + pool + match_exposure_cap)`) with a two-layer model that is explainable in one sentence:

> **"The house will double your bet up to 100 coins. Beyond that, you win other people's money — up to 5× your stake."**

The house pool survives as backend accounting only (it funds house top-ups pool-first and absorbs surpluses) and disappears from all player-facing copy.

## The payout rule (spec)

For each winning bet with stake `S`, where `P` = sum of losing stakes (the pot) and `W` = sum of winning stakes:

```
raw_share    = div(S * P, W)                      # pro-rata by stake, integer floor
capped_share = min(raw_share, k * S)              # k = max_payout_multiple (5)
winnings     = max(capped_share, min(S, H))       # H = house_match_per_person (100)
total_back   = S + winnings
```

Notes:
- Floor ≤ ceiling always (`min(S,H) ≤ S ≤ k*S`), so clamp order can't conflict.
- **No redistribution**: when one winner hits their `k×` ceiling, the unclaimed pot goes to the house pool, NOT to other winners. Each bettor's payout must be computable from only their stake, the pot, and the winning side's total.
- The house never pays more than `min(S, H)` per winner per match, regardless of k.

### Accounting (per resolution)

```
house_topup = Σ max(winnings_i − capped_share_i, 0)      # floor money
pot_surplus = P − Σ capped_share_i                        # ≥ 0: ceiling clips + flooring remainders
pool_draw   = min(pool_balance, house_topup)              # top-ups funded pool-first
minted      = house_topup − pool_draw                     # house prints only when pool is dry
pool_delta  = pot_surplus − pool_draw                     # signed net pool movement
```

No-winners case is unchanged: `pool_delta = losing_stakes` (all losing stakes flow to pool), everything else zero/empty.

### Worked examples (use as test vectors)

1. Contested, no clamps: winners Alice 200 / Bob 50 / Carol 10 (W=260), pot P=390 (ratio 1.5).
   Alice wins 300, Bob 75, Carol 15. Pot exactly consumed. `house_topup=0, pool_delta=0`.
2. Solo winner, stake 100, empty pot: winnings 100 (floor). `house_topup=100`.
3. Solo winner, stake 500, empty pot: winnings 100 (floor is `min(500,100)`).
4. Solo winner, stake 40, empty pot: winnings 40 (house matches 1×, not flat 100).
5. Ceiling: sole winner staked 20, pot 500: raw 500 → capped 100 (5×20). Winnings 100,
   `pot_surplus=400 → pool_delta=400`, no house money.
6. Tiny-stake griefer: stake 1 wins vs pot 500: winnings 5. Surplus 495 to pool.
7. Pile-on floors: Alice 100 + Bob 100 win, pot 10: raw 5 each → floored to 100 each.
   `house_topup=190`, pot fully consumed via capped shares (5+5).
8. Pool-first funding: pool 60, `house_topup=100` → `pool_draw=60, minted=40, pool_delta=−60`.

## Changes by file

### 1. `apps/ddbm/lib/ddbm/economy/config.ex`

In `@defaults`: **remove** `match_exposure_cap: 500`; **add** `house_match_per_person: 100` and `max_payout_multiple: 5`. (Config module metaprograms accessors from `@defaults` — nothing else needed.)

### 2. `apps/ddbm/lib/ddbm/betting.ex` — rewrite `compute_payouts/3` (~line 863)

- Keep signature `compute_payouts(bets, outcome, pool_balance \\ 0)` and keep it pure.
- Return the same map shape minus one key: `%{winners: [%{bet:, winnings:, total:}], losers:, winning_stakes:, losing_stakes:, pool_delta:, pool_draw:, minted:}`. **Remove `allowed_winnings`** (no longer meaningful; only consumers are tests, see §5).
- Rewrite the `@doc` (and the moduledoc-level payout description around line 840–862) to document the new model.
- `pay_out/4` and `apply_pool_delta/2` consume `winners/losers/pool_delta` only — they should work unchanged. Verify, don't assume.
- `potential_payout/2` (line ~911) delegates to `compute_payouts` — automatically correct, no change.

### 3. `apps/ddbm_discord/lib/ddbm_discord/bet_interactions.ex` — show potential payout on bet

In `handle_modal` for `"betmodal:..."` (~line 68–74), the success reply is currently:
`"✅ Bet **#{amount}** on **#{String.upcase(side)}** for match ##{match.id}."`

After `{:ok, bet}`, reload the match (`Betting.get_match(id)`) and call `Betting.potential_payout(match, bet)`; extend the reply, e.g.:
`"✅ Bet **#{amount}** on **#{String.upcase(side)}** for match ##{match.id}.\nIf it wins you'd currently get **#{estimate.total}** back (#{estimate.winnings} winnings). This can grow as coins land on the other side."`

### 4. `apps/ddbm_discord/lib/ddbm_discord/match_embed.ex` — footer copy only

`footer_text/1` currently branches on `Economy.pool_balance` and shows "House pool: N coins". Replace both branches with a single pool-free footer, pulling the numbers from config (never hardcode):

`"Market ##{id} • One bet per person • House matches up to #{H} • Win up to #{k}× from the other side"`

**Do not touch anything else in this module** — the field/bettor-visibility logic was just reworked (bettors hidden until lock, no Market-activity field).

### 5. Tests

`apps/ddbm/test/ddbm/betting_test.exs` is the main money-path suite (CLAUDE.md requires context tests for payout math):

- `describe "compute_payouts/2 (pure math)"` (~line 229): rewrite for the new model. Existing tests reference `allowed_winnings` (lines ~235, 249, 277, 499, 524) and override `match_exposure_cap` via `Application.put_env(:ddbm, Ddbm.Economy, ...)` (lines ~272, 490, 571) — update all of these; config overrides now target `house_match_per_person` / `max_payout_multiple`.
- Cover at minimum the 8 worked examples above, plus:
  - mixed winners where the floor binds for a small staker but not a large one (verify per-winner math and that totals reconcile: `Σ winnings = Σ capped_share + house_topup`);
  - "potential payout uses the same payout computation" test (~line 210) should keep passing as-is;
  - pool integration tests around lines 480–580 (pool_draw/minted/pool_delta through real resolutions) need their expected numbers recomputed under the new model.
- `apps/ddbm_discord/test/match_board_test.exs`: the winner-announcement assertion (`"<@802> +200 coins (stake 100 + 100)"`) still holds under the new model (solo 100 bet → floor 100). The footer assertion is `=~ "Market ##{match.id}"` — still fine. Check nothing asserts the old footer tail ("Returns depend on the final pool") — `match_embed_test.exs` line ~94 does: update it.
- Grep the whole repo for `match_exposure_cap` and `allowed_winnings` when done — zero references may remain outside git history.

### 6. Explicitly out of scope

- `apps/ddbm_web/lib/ddbm_web/live/betting_live.ex`: its payout estimate uses `potential_payout` (auto-correct). The "Overflow pool" stat card (line ~78) is admin-facing telemetry and may stay.
- Embed field layout, bettor visibility, no-bet-market deletion (already done in the working tree).
- Pool mechanics in `Ddbm.Economy` (pseudo-user ledger) — unchanged.

## Verification

1. `mix precommit` (compile --warnings-as-errors, format, full test suite) — must be fully green.
2. Sanity-check the invariant in tests: for any resolution, coins destroyed = coins created ⇔ `Σ losing_stakes + minted = Σ winnings + pool_delta` reconciles per the accounting section (`pool_draw` is already included in signed `pool_delta`).
3. Note: the working tree already contains uncommitted embed-clarity changes (hidden bettors, deleted no-bet markets). Build on top of them; do not revert.
