defmodule Ddbm.BettingTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting
  alias Ddbm.Betting.Bet
  alias Ddbm.Economy
  alias Ddbm.Economy.LedgerEntry
  alias Ddbm.Riot

  @guild "g1"

  defp open_match(creator, opts \\ []) do
    {:ok, match} =
      Betting.open_match(%{
        guild_id: @guild,
        title: Keyword.get(opts, :title, "Will they win?"),
        created_by: creator,
        subject_discord_id: Keyword.get(opts, :subject),
        locks_in_minutes: Keyword.get(opts, :locks_in_minutes),
        track_result: Keyword.get(opts, :track_result, false)
      })

    match
  end

  defp ledger_count(reason) do
    LedgerEntry |> where([e], e.reason == ^reason) |> Repo.aggregate(:count)
  end

  defp riot_link!(discord_id, display_name, puuid \\ nil) do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: discord_id, display_name: display_name})

    if puuid,
      do:
        Riot.create_account(link, %{puuid: puuid, platform_id: "NA1", regional_route: "AMERICAS"})

    link
  end

  describe "open_match/1" do
    test "creates an open match with a future lock time" do
      match = open_match("creator")
      assert match.state == "open"
      assert DateTime.compare(match.locks_at, DateTime.utc_now()) == :gt
    end

    test "enforces max open matches per creator" do
      _m1 = open_match("creator")
      _m2 = open_match("creator")

      assert {:error, :too_many_open_matches} =
               Betting.open_match(%{guild_id: @guild, title: "x", created_by: "creator"})

      # A different creator is unaffected.
      assert %{state: "open"} = open_match("other")
    end

    test "tracked matches require a linked subject with synced puuids" do
      attrs = %{guild_id: @guild, title: "tracked", created_by: "creator", track_result: true}
      assert {:error, :tracking_requires_subject} = Betting.open_match(attrs)

      assert {:error, :subject_not_linked} =
               Betting.open_match(Map.put(attrs, :subject_discord_id, "subject"))

      riot_link!("subject", "Subject")

      assert {:error, :subject_has_no_puuids} =
               Betting.open_match(Map.put(attrs, :subject_discord_id, "subject"))

      link = Riot.get_link_by_discord_id("subject")

      {:ok, _} =
        Riot.create_account(link, %{
          puuid: "puuid-subject",
          platform_id: "NA1",
          regional_route: "AMERICAS"
        })

      assert {:ok, %{auto: false, auto_status: "searching"} = tracked} =
               Betting.open_match(Map.put(attrs, :subject_discord_id, "subject"))

      assert DateTime.diff(tracked.locks_at, tracked.inserted_at, :second) in 299..301

      assert {:error, :tracked_lock_too_late} =
               attrs
               |> Map.put(:subject_discord_id, "subject")
               |> Map.put(:locks_in_minutes, 6)
               |> Betting.open_match()
    end
  end

  describe "tracked Riot correlation" do
    setup do
      riot_link!("subject", "Subject", "puuid-subject")

      %{match: open_match("creator", subject: "subject", track_result: true)}
    end

    test "attach_riot_match transitions searching to awaiting_result", %{match: match} do
      assert {:ok, attached} =
               Betting.attach_riot_match(match, %{
                 riot_game_id: "123",
                 riot_platform_id: "NA1",
                 riot_match_id: "NA1_123",
                 riot_regional_route: "AMERICAS",
                 subject_puuid: "puuid-subject",
                 game_started_at: DateTime.add(DateTime.utc_now(), -600, :second),
                 game_ended_at: DateTime.utc_now()
               })

      assert attached.auto_status == "awaiting_result"
      assert attached.riot_match_id == "NA1_123"
      assert attached.game_ended_at
    end

    test "duplicate Riot games are rejected", %{match: match} do
      _existing = open_auto("123")

      assert {:error, :duplicate_game} =
               Betting.attach_riot_match(match, %{
                 riot_game_id: "123",
                 riot_platform_id: "NA1",
                 riot_match_id: "NA1_123",
                 riot_regional_route: "AMERICAS",
                 subject_puuid: "puuid-subject",
                 game_started_at: DateTime.add(DateTime.utc_now(), -600, :second),
                 game_ended_at: DateTime.utc_now()
               })
    end
  end

  describe "place_bet/4 rules" do
    test "happy path escrows the stake" do
      match = open_match("creator")

      assert {:ok, %Bet{amount: 100, side: "win", status: "active"}} =
               Betting.place_bet(match, "alice", "win", 100)

      # Started with 500 grant, staked 100.
      assert Economy.balance("alice") == 400
    end

    test "rejects a bet once locks_at has passed even while state is open" do
      match = open_match("creator", locks_in_minutes: -1)
      assert match.state == "open"
      assert {:error, :locked} = Betting.place_bet(match, "alice", "win", 100)
    end

    test "rejects a bet on a locked match" do
      match = open_match("creator")
      {:ok, locked} = Betting.lock_match(match, "creator")
      assert {:error, :locked} = Betting.place_bet(locked, "alice", "win", 100)
    end

    test "rejects amount over the per-bet house cap" do
      match = open_match("creator")
      assert {:error, :over_match_cap} = Betting.place_bet(match, "alice", "win", 300)
    end

    test "rejects non-positive amount" do
      match = open_match("creator")
      assert {:error, :invalid_amount} = Betting.place_bet(match, "alice", "win", 0)
    end

    test "enforces the per-user daily stake cap" do
      m1 = open_match("creator")
      m2 = open_match("creator")
      assert {:ok, _} = Betting.place_bet(m1, "alice", "win", 250)
      assert {:ok, _} = Betting.place_bet(m2, "alice", "win", 250)
      # 500 already staked today; any further stake exceeds the cap.
      m3 = open_match("creator2")
      assert {:error, :over_daily_cap} = Betting.place_bet(m3, "alice", "win", 1)
    end

    test "subject must bet win on their own match" do
      match = open_match("creator", subject: "subject")
      assert {:error, :subject_must_bet_win} = Betting.place_bet(match, "subject", "lose", 50)
      assert {:ok, _} = Betting.place_bet(match, "subject", "win", 50)
    end

    test "one bet per user per match" do
      match = open_match("creator")
      assert {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      assert {:error, :already_bet} = Betting.place_bet(match, "alice", "lose", 50)
    end

    test "insufficient balance fails without writing a bet or ledger entry" do
      # Grant 500, drain to 40.
      Economy.ensure_starting_grant("poor")
      {:ok, _} = Economy.debit("poor", 460, "admin_adjust", "drain")
      assert Economy.balance("poor") == 40

      match = open_match("creator")
      assert {:error, :insufficient_balance} = Betting.place_bet(match, "poor", "win", 100)
      assert Betting.get_user_bet(match.id, "poor") == nil
      assert Economy.balance("poor") == 40
    end
  end

  describe "user bet visibility" do
    test "lists only active bets on open or locked matches" do
      open = open_match("creator-a")
      resolved = open_match("creator-b")
      canceled = open_match("creator-c")

      {:ok, open_bet} = Betting.place_bet(open, "alice", "win", 50)
      {:ok, _} = Betting.place_bet(resolved, "alice", "win", 50)
      {:ok, _} = Betting.place_bet(canceled, "alice", "win", 50)
      {:ok, :resolved, _} = Betting.resolve_match(resolved, "win", "creator-b")
      {:ok, _} = Betting.cancel_match(canceled, "creator-c")

      assert [listed] = Betting.list_user_active_bets(@guild, "alice")
      assert listed.id == open_bet.id
      assert listed.match.id == open.id
      assert Ecto.assoc_loaded?(listed.match.bets)
    end

    test "potential payout uses the same pool-aware payout computation" do
      match = open_match("creator")
      {:ok, alice} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _bob} = Betting.place_bet(match, "bob", "lose", 100)
      match = Betting.get_match!(match.id)

      expected =
        match.bets
        |> Betting.compute_payouts("win", Economy.pool_balance(@guild))
        |> Map.fetch!(:winners)
        |> Enum.find(&(&1.bet.id == alice.id))

      assert Betting.potential_payout(match, alice) == %{
               stake: 100,
               winnings: expected.winnings,
               total: expected.total
             }
    end
  end

  describe "compute_payouts/2 (pure math)" do
    defp bet(id, user, side, amount), do: %{id: id, user_id: user, side: side, amount: amount}

    test "balanced two-sided match, cap does not bind" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 100)]

      %{winners: [w], winning_stakes: ws, losing_stakes: ls, allowed_winnings: allowed} =
        Betting.compute_payouts(bets, "win")

      assert ws == 100
      assert ls == 100
      assert allowed == 100
      assert w.winnings == 100
      assert w.total == 200
    end

    test "one-sided pile-on scales pro-rata to the exposure cap" do
      # 5 x 250 on the winner, nothing opposite. Default exposure cap 500.
      bets = for i <- 1..5, do: bet(i, "u#{i}", "win", 250)

      %{winners: winners, winning_stakes: ws, allowed_winnings: allowed} =
        Betting.compute_payouts(bets, "win")

      assert ws == 1250
      assert allowed == 500
      assert Enum.all?(winners, &(&1.winnings == 100))
      assert Enum.all?(winners, &(&1.total == 350))
    end

    test "no winners: everyone loses, nothing paid" do
      bets = [bet(1, "a", "lose", 100), bet(2, "b", "lose", 50)]
      result = Betting.compute_payouts(bets, "win")
      assert result.winners == []
      assert length(result.losers) == 2
    end

    test "no bets: nothing to pay" do
      assert %{winners: [], losers: []} = Betting.compute_payouts([], "win")
    end

    test "indivisible remainders are not minted" do
      # Shrink the exposure cap to force a fractional split.
      prev = Application.get_env(:ddbm, Ddbm.Economy, [])
      Application.put_env(:ddbm, Ddbm.Economy, Keyword.put(prev, :match_exposure_cap, 10))
      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Economy, prev) end)

      # winners 5+5+5 = 15 on win, no losers -> allowed = min(15, 0+10) = 10.
      bets = [bet(1, "a", "win", 5), bet(2, "b", "win", 5), bet(3, "c", "win", 5)]
      %{winners: winners, allowed_winnings: allowed} = Betting.compute_payouts(bets, "win")

      assert allowed == 10
      # floor(5 * 10 / 15) = 3 each; total minted 9 < 10 (remainder burned).
      assert Enum.all?(winners, &(&1.winnings == 3))
      assert Enum.sum(Enum.map(winners, & &1.winnings)) == 9
    end
  end

  describe "resolve_match/3 end-to-end payouts" do
    test "resolver without a stake pays out immediately" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 100)

      alice_before = Economy.balance("alice")
      bob_before = Economy.balance("bob")

      assert {:ok, :resolved, resolved} = Betting.resolve_match(match, "win", "creator")
      assert resolved.state == "resolved"
      assert resolved.outcome == "win"

      # Alice: stake back + 100 winnings.
      assert Economy.balance("alice") == alice_before + 200
      # Bob unchanged (stake already burned at bet time).
      assert Economy.balance("bob") == bob_before

      alice_bet = Betting.get_user_bet(match.id, "alice")
      bob_bet = Betting.get_user_bet(match.id, "bob")
      assert alice_bet.status == "won"
      assert alice_bet.payout == 100
      assert bob_bet.status == "lost"
    end

    test "re-resolving is guarded and mints no extra payouts" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 100)
      {:ok, :resolved, resolved} = Betting.resolve_match(match, "win", "creator")

      payouts_after_first = ledger_count("bet_payout")
      assert {:error, :not_resolvable} = Betting.resolve_match(resolved, "win", "creator")
      assert ledger_count("bet_payout") == payouts_after_first
    end

    test "unauthorized actor cannot resolve" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      assert {:error, :unauthorized} = Betting.resolve_match(match, "win", "randomuser")
    end
  end

  describe "resolve_match/3 with a staked resolver needs confirmation" do
    test "resolution is held pending, then a different bettor confirms and pays out" do
      match = open_match("creator")
      # Creator has a stake -> resolution must be confirmed by another party.
      {:ok, _} = Betting.place_bet(match, "creator", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 100)

      creator_before = Economy.balance("creator")

      assert {:ok, :pending_confirmation, pending} =
               Betting.resolve_match(match, "win", "creator")

      assert pending.state == "locked"
      assert pending.outcome == "win"
      assert pending.resolved_by == "creator"
      assert Betting.pending_confirmation?(pending)
      # No payout yet.
      assert Economy.balance("creator") == creator_before

      # Resolver cannot self-confirm.
      assert {:error, :cannot_self_confirm} = Betting.confirm_resolution(pending, "creator")

      assert {:ok, :resolved, resolved} = Betting.confirm_resolution(pending, "bob")
      assert resolved.state == "resolved"
      assert resolved.confirmed_by == "bob"
      # Creator paid: stake back + 100 winnings.
      assert Economy.balance("creator") == creator_before + 200
    end
  end

  describe "auto_lock_due_matches/0" do
    test "locks open matches whose lock time has passed and leaves others open" do
      due = open_match("creator", locks_in_minutes: -1)
      future = open_match("creator")

      locked = Betting.auto_lock_due_matches()
      assert Enum.map(locked, & &1.id) == [due.id]

      assert Betting.get_match(due.id).state == "locked"
      assert Betting.get_match(future.id).state == "open"
    end
  end

  describe "pubsub notifications" do
    test "successful mutations broadcast {:match_changed, id, guild}" do
      Betting.subscribe()
      match = open_match("creator")
      assert_receive {:match_changed, id, @guild} when id == match.id

      {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      assert_receive {:match_changed, id, @guild} when id == match.id
    end
  end

  describe "open_auto_match/1 and system resolution" do
    defp open_auto(riot_game_id, opts \\ []) do
      {:ok, match} =
        Betting.open_auto_match(%{
          guild_id: @guild,
          title: Keyword.get(opts, :title, "Will Alice win? (League)"),
          subject_discord_id: Keyword.get(opts, :subject, "subject-1"),
          riot_game_id: riot_game_id,
          riot_platform_id: "NA1",
          riot_match_id: "NA1_#{riot_game_id}",
          riot_regional_route: "AMERICAS",
          subject_puuid: "puuid-subject",
          game_started_at: DateTime.utc_now(),
          locks_at: DateTime.add(DateTime.utc_now(), 300, :second)
        })

      match
    end

    test "creates a system-owned auto match with riot fields" do
      match = open_auto("g-100")

      assert match.auto
      assert match.created_by == "system"
      assert match.state == "open"
      assert match.auto_status == "watching"
      assert match.riot_game_id == "g-100"
      assert match.riot_match_id == "NA1_g-100"
      assert DateTime.compare(match.locks_at, DateTime.utc_now()) == :gt
    end

    test "has no per-creator cap, but dedupes on riot_game_id" do
      # More auto matches than max_open_matches_per_creator (2) is fine.
      for i <- 1..3, do: open_auto("g-#{i}")

      assert {:error, :duplicate_game} =
               Betting.open_auto_match(%{
                 guild_id: @guild,
                 title: "dupe",
                 riot_game_id: "g-1",
                 locks_at: DateTime.add(DateTime.utc_now(), 300, :second)
               })
    end

    test "system_resolve_match/2 pays out without confirmation even when bettors exist" do
      match = open_auto("g-1")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 100)

      assert {:ok, :resolved, resolved} = Betting.system_resolve_match(match, "win")
      assert resolved.state == "resolved"
      assert resolved.resolved_by == "system"
      refute Betting.pending_confirmation?(resolved)
      # 500 grant - 100 stake + 200 payout (stake back + matched winnings).
      assert Economy.balance("alice") == 600
    end

    test "system_resolve_match/2 rejects double resolution and bad outcomes" do
      match = open_auto("g-1")
      {:ok, :resolved, resolved} = Betting.system_resolve_match(match, "win")

      assert {:error, :not_resolvable} = Betting.system_resolve_match(resolved, "win")
      assert {:error, :invalid_outcome} = Betting.system_resolve_match(match, "draw")
    end

    test "system_cancel_match/1 refunds like a manual cancel, but only pre-resolution" do
      match = open_auto("g-1")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)

      assert {:ok, canceled} = Betting.system_cancel_match(match)
      assert canceled.state == "canceled"
      assert Economy.balance("alice") == 500

      assert {:error, :not_cancelable} = Betting.system_cancel_match(canceled)
    end

    test "mark_game_ended/2 and mark_abandoned/1 update auto status and notify" do
      Betting.subscribe()
      match = open_auto("g-1")

      {:ok, ended} = Betting.mark_game_ended(match, DateTime.utc_now())
      assert ended.auto_status == "awaiting_result"
      assert ended.game_ended_at != nil

      {:ok, abandoned} = Betting.mark_abandoned(ended)
      assert abandoned.auto_status == "abandoned"
      assert abandoned.state == "open"

      assert_receive {:betting_notice, @guild, text}
      assert text =~ "##{match.id}"
    end

    test "existing_riot_game_ids/1 reports known games in any state" do
      match = open_auto("g-1")
      {:ok, _} = Betting.system_cancel_match(match)
      open_auto("g-2")

      ids = Betting.existing_riot_game_ids(["g-1", "g-2", "g-3"])
      assert MapSet.member?(ids, "g-1")
      assert MapSet.member?(ids, "g-2")
      refute MapSet.member?(ids, "g-3")
    end
  end

  describe "compute_payouts/3 with an overflow pool" do
    defp cap!(value) do
      prev = Application.get_env(:ddbm, Ddbm.Economy, [])
      Application.put_env(:ddbm, Ddbm.Economy, Keyword.put(prev, :match_exposure_cap, value))
      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Economy, prev) end)
    end

    test "zero pool reproduces the pool-less math with zeroed pool fields" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 100)]

      result = Betting.compute_payouts(bets, "win", 0)
      assert result == Betting.compute_payouts(bets, "win")
      assert %{pool_delta: 0, pool_draw: 0, minted: 0, allowed_winnings: 100} = result
    end

    test "no winners: losing stakes flow into the pool instead of burning" do
      bets = [bet(1, "a", "lose", 100), bet(2, "b", "lose", 50)]

      assert %{winners: [], pool_delta: 150, pool_draw: 0, minted: 0} =
               Betting.compute_payouts(bets, "win", 40)
    end

    test "surplus losing stakes deposit into the pool" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 250)]

      %{winners: [w], pool_delta: delta, pool_draw: 0, minted: 0} =
        Betting.compute_payouts(bets, "win", 0)

      # Winner is fully matched (100); the unpaid 150 of losing stakes pools.
      assert w.winnings == 100
      assert delta == 150
    end

    test "the pool raises allowed winnings and funds shortfall before minting" do
      # ws = 750, no losers, pool 100, cap 500 -> allowed = 600.
      bets = for i <- 1..3, do: bet(i, "u#{i}", "win", 250)

      %{winners: winners, allowed_winnings: 600, pool_draw: 100, minted: 500, pool_delta: -100} =
        Betting.compute_payouts(bets, "win", 100)

      assert Enum.all?(winners, &(&1.winnings == 200))
    end

    test "minting stays capped at the exposure cap once the pool is drained" do
      cap!(50)
      bets = [bet(1, "a", "win", 250)]

      %{winners: [w], pool_draw: 30, minted: 50, pool_delta: -30} =
        Betting.compute_payouts(bets, "win", 30)

      # allowed = min(250, 0 + 30 + 50) = 80.
      assert w.winnings == 80
    end

    test "flooring remainders land in the pool" do
      cap!(0)
      # ws = 6, losers 5 -> allowed 5; each winner floors to 2; remainder 1 pools.
      bets = [bet(1, "a", "win", 3), bet(2, "b", "win", 3), bet(3, "c", "lose", 5)]

      assert %{pool_delta: 1, pool_draw: 0, minted: 0} = Betting.compute_payouts(bets, "win", 0)
    end
  end

  describe "overflow pool end-to-end (pay_out transaction)" do
    test "surplus deposits into the pool, then funds a later shortfall in the same guild" do
      # Match 1: winner matched 100, surplus 100 of losing stakes -> pool.
      m1 = open_match("creator")
      {:ok, _} = Betting.place_bet(m1, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(m1, "bob", "lose", 200)
      {:ok, :resolved, _} = Betting.resolve_match(m1, "win", "creator")

      assert Economy.pool_balance(@guild) == 100

      deposit =
        Repo.get_by(LedgerEntry,
          user_id: Economy.pool_user_id(@guild),
          reason: "pool_deposit"
        )

      assert deposit.amount == 100
      assert deposit.ref_id == "match:#{m1.id}"

      # Match 2: one-sided winner; shrink the cap so the pool must contribute.
      prev = Application.get_env(:ddbm, Ddbm.Economy, [])
      Application.put_env(:ddbm, Ddbm.Economy, Keyword.put(prev, :match_exposure_cap, 50))
      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Economy, prev) end)

      m2 = open_match("creator")
      {:ok, _} = Betting.place_bet(m2, "charlie", "win", 250)
      {:ok, :resolved, _} = Betting.resolve_match(m2, "win", "creator")

      # allowed = min(250, 0 + 100 pool + 50 cap) = 150; pool fully drained.
      assert Economy.pool_balance(@guild) == 0
      assert Economy.balance("charlie") == 500 - 250 + 250 + 150

      withdrawal =
        Repo.get_by(LedgerEntry,
          user_id: Economy.pool_user_id(@guild),
          reason: "pool_withdrawal"
        )

      assert withdrawal.amount == -100
      assert withdrawal.ref_id == "match:#{m2.id}"
    end

    test "pools are per guild" do
      m1 = open_match("creator")
      {:ok, _} = Betting.place_bet(m1, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(m1, "bob", "lose", 200)
      {:ok, :resolved, _} = Betting.resolve_match(m1, "win", "creator")
      assert Economy.pool_balance(@guild) == 100

      {:ok, m2} = Betting.open_match(%{guild_id: "g2", title: "other guild", created_by: "c2"})
      {:ok, _} = Betting.place_bet(m2, "dave", "win", 100)
      {:ok, :resolved, _} = Betting.resolve_match(m2, "win", "c2")

      # g2's shortfall was house-minted; g1's pool is untouched, g2's is empty.
      assert Economy.pool_balance(@guild) == 100
      assert Economy.pool_balance("g2") == 0
      assert Economy.balance("dave") == 500 - 100 + 200
    end

    test "a rejected re-resolution mints no extra pool entries" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 200)
      {:ok, :resolved, resolved} = Betting.resolve_match(match, "win", "creator")

      deposits = ledger_count("pool_deposit")
      assert {:error, :not_resolvable} = Betting.resolve_match(resolved, "win", "creator")
      assert ledger_count("pool_deposit") == deposits
      assert Economy.pool_balance(@guild) == 100
    end

    test "cancel leaves the pool untouched" do
      # Seed the guild pool.
      {:ok, _} = Economy.credit(Economy.pool_user_id(@guild), 100, "pool_deposit", "match:999")

      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 50)
      {:ok, _} = Betting.cancel_match(match, "creator")

      assert Economy.pool_balance(@guild) == 100
      assert ledger_count("pool_withdrawal") == 0
      # Only the seed entry exists.
      assert ledger_count("pool_deposit") == 1
    end
  end

  describe "cancel_match/2" do
    test "refunds every active bet and marks the match canceled" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 50)

      assert {:ok, canceled} = Betting.cancel_match(match, "creator")
      assert canceled.state == "canceled"

      # Both fully refunded back to their 500 grant.
      assert Economy.balance("alice") == 500
      assert Economy.balance("bob") == 500
      assert Betting.get_user_bet(match.id, "alice").status == "refunded"
    end

    test "re-canceling is guarded and mints no extra refunds" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, canceled} = Betting.cancel_match(match, "creator")

      refunds_after_first = ledger_count("bet_refund")
      assert {:error, :not_cancelable} = Betting.cancel_match(canceled, "creator")
      assert ledger_count("bet_refund") == refunds_after_first
    end
  end
end
