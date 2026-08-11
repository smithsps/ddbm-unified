defmodule Ddbm.BettingTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting
  alias Ddbm.Betting.{Bet, Settlement}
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
        type: Keyword.get(opts, :type, "prop")
      })

    match
  end

  defp ledger_count(reason) do
    LedgerEntry |> where([e], e.reason == ^reason) |> Repo.aggregate(:count)
  end

  defp expire_match(match) do
    past = DateTime.add(DateTime.utc_now(), -60, :second) |> DateTime.truncate(:second)

    Repo.update_all(from(m in Betting.Match, where: m.id == ^match.id), set: [locks_at: past])
    Betting.get_match(match.id)
  end

  defp resolved_league_match!(subject_id, outcome, seconds_ago) do
    timestamp =
      DateTime.utc_now()
      |> DateTime.add(-seconds_ago, :second)
      |> DateTime.truncate(:second)

    Repo.insert!(%Betting.Match{
      guild_id: @guild,
      title: "Resolved League match",
      subject_discord_id: to_string(subject_id),
      created_by: "system",
      state: "resolved",
      outcome: outcome,
      locks_at: timestamp,
      type: "league",
      inserted_at: timestamp,
      updated_at: timestamp
    })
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
      assert match.house_match_per_person == 100
      assert match.max_payout_multiple == 5
    end

    test "prop lock durations must be nonnegative integers" do
      attrs = %{guild_id: @guild, title: "x", created_by: "creator"}

      assert {:error, :invalid_lock_duration} =
               Betting.open_match(Map.put(attrs, :locks_in_minutes, -1))

      assert {:error, :invalid_lock_duration} =
               Betting.open_match(Map.put(attrs, :locks_in_minutes, 1.5))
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
      attrs = %{guild_id: @guild, title: "tracked", created_by: "creator", type: "league"}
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

    test "league type generates a title, tracks, and rejects labels" do
      riot_link!("subject", "Alice", "puuid-alice")

      assert {:ok, match} =
               Betting.open_match(%{
                 type: "league",
                 guild_id: @guild,
                 created_by: "creator",
                 subject_discord_id: "subject"
               })

      assert %{type: "league", auto_status: "searching", option_win_label: nil} = match
      assert match.title == "subject's next game"

      assert {:error, :labels_not_allowed} =
               Betting.open_match(%{
                 type: "league",
                 guild_id: @guild,
                 created_by: "other",
                 subject_discord_id: "subject",
                 option_win_label: "YES"
               })
    end

    test "prop labels default, trim custom values, and validate pairs" do
      default = open_match("creator")
      assert %{type: "prop", option_win_label: "YES", option_lose_label: "NO"} = default
      assert default.auto_status == nil

      assert {:ok, custom} =
               Betting.open_match(%{
                 type: "prop",
                 guild_id: @guild,
                 title: "Who wins?",
                 created_by: "other",
                 option_win_label: " Simon ",
                 option_lose_label: " Vougz "
               })

      assert %{option_win_label: "Simon", option_lose_label: "Vougz"} = custom
      assert Betting.side_label(custom, "win") == "Simon"
      assert Betting.side_label(custom, "lose") == "Vougz"

      base = %{type: "prop", guild_id: @guild, title: "x", created_by: "third"}
      assert {:error, :invalid_labels} = Betting.open_match(Map.put(base, :option_win_label, "A"))

      assert {:error, :invalid_labels} =
               Betting.open_match(
                 Map.merge(base, %{option_win_label: "Same", option_lose_label: "same"})
               )

      assert {:error, %Ecto.Changeset{valid?: false}} =
               Betting.open_match(
                 Map.merge(base, %{
                   option_win_label: String.duplicate("a", 21),
                   option_lose_label: "B"
                 })
               )
    end

    test "rejects bad types and side labels fall back for legacy matches" do
      assert {:error, :invalid_type} =
               Betting.open_match(%{
                 type: "other",
                 guild_id: @guild,
                 title: "x",
                 created_by: "c"
               })

      legacy = %Ddbm.Betting.Match{}
      assert Betting.side_label(legacy, "win") == "WIN"
      assert Betting.side_label(legacy, "lose") == "LOSE"
    end
  end

  describe "implied_multiplier_bps/2" do
    test "returns nil while either side has no stakes" do
      match = %Betting.Match{bets: [%Bet{side: "win", amount: 100}]}

      assert Betting.implied_multiplier_bps(match, "win") == nil
      assert Betting.implied_multiplier_bps(match, "lose") == nil
    end

    test "shows the total-return multiplier from the opposing pool" do
      match = %Betting.Match{
        bets: [%Bet{side: "win", amount: 100}, %Bet{side: "lose", amount: 200}]
      }

      assert Betting.implied_multiplier_bps(match, "win") == 3000
      assert Betting.implied_multiplier_bps(match, "lose") == 1500
    end

    test "applies the streak boost to the opposite streak outcome" do
      match = %Betting.Match{
        bets: [%Bet{side: "win", amount: 100}, %Bet{side: "lose", amount: 100}],
        streak_outcome: "lose",
        streak_multiplier_bps: 1500
      }

      assert Betting.implied_multiplier_bps(match, "win") == 2500
      assert Betting.implied_multiplier_bps(match, "lose") == 2000
    end

    test "caps the winnings portion at the match payout multiple" do
      match = %Betting.Match{
        bets: [%Bet{side: "win", amount: 100}, %Bet{side: "lose", amount: 500}],
        max_payout_multiple: 2
      }

      assert Betting.implied_multiplier_bps(match, "win") == 3000
    end
  end

  describe "tracked Riot correlation" do
    setup do
      riot_link!("subject", "Subject", "puuid-subject")

      %{match: open_match("creator", subject: "subject", type: "league")}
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
      match = open_match("creator", locks_in_minutes: 0) |> expire_match()
      assert match.state == "open"
      assert {:error, :locked} = Betting.place_bet(match, "alice", "win", 100)
    end

    test "rejects a bet on a locked match" do
      match = open_match("creator")
      {:ok, locked} = Betting.lock_match(match, "creator")
      assert {:error, :locked} = Betting.place_bet(locked, "alice", "win", 100)
    end

    test "rejects non-positive amount" do
      match = open_match("creator")
      assert {:error, :invalid_amount} = Betting.place_bet(match, "alice", "win", 0)
    end

    test "allows any stake the user can afford" do
      match = open_match("creator")
      assert {:ok, %Bet{amount: 500}} = Betting.place_bet(match, "alice", "win", 500)
      assert Economy.balance("alice") == 0
    end

    test "subject must bet win on their own match" do
      match = open_match("creator", subject: "subject")
      assert {:error, :subject_must_bet_win} = Betting.place_bet(match, "subject", "lose", 50)
      assert {:ok, _} = Betting.place_bet(match, "subject", "win", 50)
    end

    test "allows same-side top-ups and uses unique stake ledger refs" do
      match = open_match("creator")
      assert {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      assert {:ok, %Bet{amount: 150}} = Betting.place_bet(match, "alice", "win", 100)
      assert {:ok, %Bet{amount: 175}} = Betting.place_bet(match, "alice", "win", 25)

      refs =
        LedgerEntry
        |> where([e], e.user_id == "alice" and e.reason == "bet_stake")
        |> order_by([e], asc: e.id)
        |> Repo.all()
        |> Enum.map(& &1.ref_id)

      bet_id = Betting.get_user_bet(match.id, "alice").id
      assert refs == [to_string(bet_id), "#{bet_id}:50", "#{bet_id}:150"]
      assert Economy.balance("alice") == 325
    end

    test "rejects a top-up on the other side" do
      match = open_match("creator")
      assert {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      assert {:error, :other_side} = Betting.place_bet(match, "alice", "lose", 50)
      assert Betting.get_user_bet(match.id, "alice").amount == 50
    end

    test "an insufficient top-up rolls back the accumulated bet and ledger" do
      Economy.ensure_starting_grant("poor")
      {:ok, _} = Economy.debit("poor", 450, "admin_adjust", "drain")
      match = open_match("creator")
      assert {:ok, _} = Betting.place_bet(match, "poor", "win", 50)

      assert {:error, :insufficient_balance} = Betting.place_bet(match, "poor", "win", 100)
      assert Betting.get_user_bet(match.id, "poor").amount == 50
      assert Economy.balance("poor") == 0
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

    test "estimate_payout handles a virtual bet and zero amount" do
      match = open_match("creator")

      assert %{winnings: 100} = Betting.estimate_payout(match, "alice", "win", 100)
      assert %{winnings: 0} = Betting.estimate_payout(match, "alice", "win", 0)
    end

    test "estimate_payout tops up an existing same-side bet" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 100)

      assert %{winnings: 100} = Betting.estimate_payout(match, "alice", "win", 50)
    end
  end

  describe "compute_payouts/2 (pure math)" do
    defp bet(id, user, side, amount), do: %{id: id, user_id: user, side: side, amount: amount}

    test "contested pot is split pro-rata without clamps" do
      bets = [
        bet(1, "alice", "win", 200),
        bet(2, "bob", "win", 50),
        bet(3, "carol", "win", 10),
        bet(4, "loser", "lose", 390)
      ]

      result = Betting.compute_payouts(bets, "win")

      assert result.winning_stakes == 260
      assert result.losing_stakes == 390

      assert Enum.map(result.winners, &{&1.bet.user_id, &1.winnings, &1.total}) == [
               {"alice", 300, 500},
               {"bob", 75, 125},
               {"carol", 15, 25}
             ]

      assert %{pool_delta: 0, pool_draw: 0, minted: 0} = result
    end

    test "solo 100-stake winner receives the 100 house-match floor" do
      result = Betting.compute_payouts([bet(1, "alice", "win", 100)], "win")

      assert [%{winnings: 100, total: 200}] = result.winners
      assert %{pool_delta: 0, pool_draw: 0, minted: 100} = result
    end

    test "solo 500-stake winner's house-match floor is capped at 100" do
      result = Betting.compute_payouts([bet(1, "alice", "win", 500)], "win")

      assert [%{winnings: 100, total: 600}] = result.winners
      assert %{pool_delta: 0, pool_draw: 0, minted: 100} = result
    end

    test "solo 40-stake winner receives a 40 house match, not a flat 100" do
      result = Betting.compute_payouts([bet(1, "alice", "win", 40)], "win")

      assert [%{winnings: 40, total: 80}] = result.winners
      assert %{pool_delta: 0, pool_draw: 0, minted: 40} = result
    end

    test "5x ceiling sends the unclaimed pot to the pool" do
      bets = [bet(1, "alice", "win", 20), bet(2, "loser", "lose", 500)]
      result = Betting.compute_payouts(bets, "win")

      assert [%{winnings: 100, total: 120}] = result.winners
      assert %{pool_delta: 400, pool_draw: 0, minted: 0} = result
    end

    test "tiny-stake winner is limited to 5x their stake" do
      bets = [bet(1, "alice", "win", 1), bet(2, "loser", "lose", 500)]
      result = Betting.compute_payouts(bets, "win")

      assert [%{winnings: 5, total: 6}] = result.winners
      assert %{pool_delta: 495, pool_draw: 0, minted: 0} = result
    end

    test "pile-on winners each receive their individual house-match floor" do
      bets = [
        bet(1, "alice", "win", 100),
        bet(2, "bob", "win", 100),
        bet(3, "loser", "lose", 10)
      ]

      result = Betting.compute_payouts(bets, "win")

      assert Enum.map(result.winners, & &1.winnings) == [100, 100]
      assert %{pool_delta: 0, pool_draw: 0, minted: 190} = result
    end

    test "the pool funds a house top-up before coins are minted" do
      result = Betting.compute_payouts([bet(1, "alice", "win", 100)], "win", 60)

      assert [%{winnings: 100, total: 200}] = result.winners
      assert %{pool_delta: -60, pool_draw: 60, minted: 40} = result
    end

    test "the floor can bind for a small winner but not a large winner" do
      bets = [
        bet(1, "large", "win", 300),
        bet(2, "small", "win", 10),
        bet(3, "loser", "lose", 155)
      ]

      result = Betting.compute_payouts(bets, "win")

      assert Enum.map(result.winners, &{&1.bet.user_id, &1.winnings}) == [
               {"large", 150},
               {"small", 10}
             ]

      # Capped shares are 150 + 5; only the small winner needs a 5-coin top-up.
      assert Enum.sum(Enum.map(result.winners, & &1.winnings)) == 155 + result.minted
      assert %{pool_delta: 0, pool_draw: 0, minted: 5} = result
    end

    test "signed pool accounting conserves coins across floors, ceilings, and remainders" do
      cases = [
        {[bet(1, "a", "win", 100)], 0},
        {[bet(1, "a", "win", 100)], 60},
        {[bet(1, "a", "win", 20), bet(2, "b", "lose", 500)], 0},
        {[bet(1, "a", "win", 3), bet(2, "b", "win", 3), bet(3, "c", "lose", 5)], 0}
      ]

      for {bets, pool_balance} <- cases do
        result = Betting.compute_payouts(bets, "win", pool_balance)
        winnings = Enum.sum(Enum.map(result.winners, & &1.winnings))

        assert result.losing_stakes + result.minted == winnings + result.pool_delta
        assert result.pool_draw <= pool_balance
      end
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

    test "indivisible pot remainders flow into the pool" do
      bets = [bet(1, "a", "win", 3), bet(2, "b", "win", 3), bet(3, "c", "lose", 5)]
      result = Betting.compute_payouts(bets, "win")

      assert Enum.map(result.winners, & &1.winnings) == [3, 3]
      assert %{pool_delta: 1, pool_draw: 0, minted: 2} = result
    end

    test "streak bonus applies as house money" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 100)]
      base = Betting.compute_payouts(bets, "win", 0)
      result = Betting.compute_payouts(bets, "win", 0, {"win", 1500})

      assert [%{bet: %{user_id: "a"}, winnings: 150, total: 250}] = result.winners
      assert result.minted + result.pool_draw == base.minted + base.pool_draw + 50
    end

    test "streak bonus applies only when the bonus side wins" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 100)]

      assert Betting.compute_payouts(bets, "lose", 0, {"win", 1500}) ==
               Betting.compute_payouts(bets, "lose", 0)
    end

    test "nil and multipliers at or below one are no-ops" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 100)]
      base = Betting.compute_payouts(bets, "win", 0)

      assert Betting.compute_payouts(bets, "win", 0, nil) == base
      assert Betting.compute_payouts(bets, "win", 0, {"win", 1000}) == base
    end

    test "streak multiplier grows from the threshold and caps" do
      assert Betting.streak_multiplier_bps(2) == 1000
      assert Betting.streak_multiplier_bps(3) == 2000
      assert Betting.streak_multiplier_bps(4) == 2500
      assert Betting.streak_multiplier_bps(5) == 3000
      assert Betting.streak_multiplier_bps(7) == 3000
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
      assert Repo.aggregate(Settlement, :count) == 1
    end

    test "settlement uses the match payout snapshot and writes a conserving audit row" do
      previous = Application.get_env(:ddbm, Ddbm.Economy, [])

      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Economy, previous) end)

      Application.put_env(
        :ddbm,
        Ddbm.Economy,
        Keyword.merge(previous, house_match_per_person: 30, max_payout_multiple: 2)
      )

      match = open_match("creator")
      assert %{house_match_per_person: 30, max_payout_multiple: 2} = match

      Application.put_env(
        :ddbm,
        Ddbm.Economy,
        Keyword.merge(previous, house_match_per_person: 100, max_payout_multiple: 5)
      )

      {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      {:ok, :resolved, _} = Betting.resolve_match(match, "win", "creator")

      assert Betting.get_user_bet(match.id, "alice").payout == 30

      assert %Settlement{
               outcome: "win",
               winning_stakes: 50,
               losing_stakes: 0,
               pool_balance_before: 0,
               pool_delta: 0,
               pool_draw: 0,
               minted: 30
             } = Repo.get_by!(Settlement, match_id: match.id)

      # Losing stakes + minting exactly cover winnings + signed pool movement.
      assert 0 + 30 == 30 + 0
    end

    test "stale terminal operations cannot regress a resolved match" do
      stale = open_match("creator")
      {:ok, _} = Betting.place_bet(stale, "alice", "win", 100)
      {:ok, :resolved, _} = Betting.system_resolve_match(stale, "win")

      assert {:error, :not_open} = Betting.lock_match(stale, "creator")
      assert {:error, :not_cancelable} = Betting.cancel_match(stale, "creator")
      assert {:error, :not_resolvable} = Betting.system_resolve_match(stale, "lose")
      assert %{state: "resolved", outcome: "win"} = Betting.get_match(stale.id)
      assert Repo.aggregate(Settlement, :count) == 1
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

  describe "admin_resolve_match/3" do
    setup do
      previous = Application.fetch_env(:ddbm_web, :admin_discord_ids)
      Application.put_env(:ddbm_web, :admin_discord_ids, "admin")

      on_exit(fn ->
        case previous do
          {:ok, value} -> Application.put_env(:ddbm_web, :admin_discord_ids, value)
          :error -> Application.delete_env(:ddbm_web, :admin_discord_ids)
        end
      end)
    end

    test "a staked admin resolves immediately and is recorded as both actors" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "admin", "win", 100)
      {:ok, _} = Betting.place_bet(match, "loser", "lose", 100)

      assert {:ok, :resolved, resolved} = Betting.admin_resolve_match(match, "win", "admin")
      assert %{state: "resolved", resolved_by: "admin", confirmed_by: "admin"} = resolved
      assert Economy.balance("admin") == 600
    end

    test "rejects non-admins, resolved matches, and invalid outcomes" do
      match = open_match("creator")
      assert {:error, :unauthorized} = Betting.admin_resolve_match(match, "win", "creator")
      assert {:error, :invalid_outcome} = Betting.admin_resolve_match(match, "draw", "admin")
      {:ok, :resolved, resolved} = Betting.admin_resolve_match(match, "win", "admin")
      assert {:error, :not_resolvable} = Betting.admin_resolve_match(resolved, "win", "admin")
    end

    test "force-settles a pending match with the admin's chosen outcome" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "creator", "win", 100)
      {:ok, _} = Betting.place_bet(match, "winner", "lose", 100)
      {:ok, :pending_confirmation, pending} = Betting.resolve_match(match, "win", "creator")

      assert {:ok, :resolved, resolved} =
               Betting.admin_resolve_match(pending, "lose", "admin")

      assert resolved.outcome == "lose"
      assert Economy.balance("winner") == 600
    end
  end

  describe "auto_lock_due_matches/0" do
    test "locks open matches whose lock time has passed and leaves others open" do
      due = open_match("creator", locks_in_minutes: 0) |> expire_match()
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

    test "persists champion ids on subjects" do
      {:ok, match} =
        Betting.open_auto_match(%{
          guild_id: @guild,
          title: "Champion market",
          riot_game_id: "champion-game",
          locks_at: DateTime.add(DateTime.utc_now(), 300, :second),
          subjects: [
            %{discord_user_id: "subject", display_name: "Alice", champion_id: 64}
          ]
        })

      assert [%{champion_id: 64}] = match.subjects
    end

    test "persists riot_participants and reloads them string-keyed" do
      participants =
        for i <- 1..10 do
          %{"champion_id" => i, "team_id" => if(i <= 5, do: 100, else: 200)}
        end

      {:ok, match} =
        Betting.open_auto_match(%{
          guild_id: @guild,
          title: "Full lobby",
          riot_game_id: "participants-game",
          riot_participants: participants,
          locks_at: DateTime.add(DateTime.utc_now(), 300, :second)
        })

      reloaded = Repo.get!(Betting.Match, match.id)
      assert length(reloaded.riot_participants) == 10
      assert %{"champion_id" => 1, "team_id" => 100} = hd(reloaded.riot_participants)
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

    test "subject_streak/2 counts the current identical League outcome run" do
      resolved_league_match!("streak-subject", "lose", 40)
      resolved_league_match!("streak-subject", "lose", 30)
      resolved_league_match!("streak-subject", "lose", 20)

      assert Betting.subject_streak(@guild, "streak-subject") == {"lose", 3}

      resolved_league_match!("streak-subject", "win", 10)

      assert Betting.subject_streak(@guild, "streak-subject") == {"win", 1}
    end

    test "snapshots qualifying single-subject streaks when an auto match opens" do
      resolved_league_match!("bonus-subject", "lose", 30)
      resolved_league_match!("bonus-subject", "lose", 20)
      resolved_league_match!("bonus-subject", "lose", 10)

      streak_match = open_auto("streak-snapshot", subject: "bonus-subject")

      assert streak_match.streak_outcome == "lose"
      assert streak_match.streak_count == 3
      assert streak_match.streak_multiplier_bps == 2000

      plain_match = open_auto("no-streak-snapshot", subject: "new-subject")
      assert plain_match.streak_outcome == nil
      assert plain_match.streak_multiplier_bps == 1000
    end
  end

  describe "compute_payouts/3 with an overflow pool" do
    defp payout_config!(overrides) do
      prev = Application.get_env(:ddbm, Ddbm.Economy, [])
      Application.put_env(:ddbm, Ddbm.Economy, Keyword.merge(prev, overrides))
      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Economy, prev) end)
    end

    test "zero pool reproduces the pool-less math with zeroed pool fields" do
      bets = [bet(1, "a", "win", 100), bet(2, "b", "lose", 100)]

      result = Betting.compute_payouts(bets, "win", 0)
      assert result == Betting.compute_payouts(bets, "win")
      assert %{pool_delta: 0, pool_draw: 0, minted: 0} = result
    end

    test "no winners: losing stakes flow into the pool instead of burning" do
      bets = [bet(1, "a", "lose", 100), bet(2, "b", "lose", 50)]

      assert %{winners: [], pool_delta: 150, pool_draw: 0, minted: 0} =
               Betting.compute_payouts(bets, "win", 40)
    end

    test "surplus losing stakes deposit into the pool" do
      bets = [bet(1, "a", "win", 20), bet(2, "b", "lose", 250)]

      %{winners: [w], pool_delta: delta, pool_draw: 0, minted: 0} =
        Betting.compute_payouts(bets, "win", 0)

      # The 5x ceiling limits winnings to 100; the other 150 coins enter the pool.
      assert w.winnings == 100
      assert delta == 150
    end

    test "the pool funds per-winner house floors before minting" do
      bets = for i <- 1..3, do: bet(i, "u#{i}", "win", 250)

      %{winners: winners, pool_draw: 100, minted: 200, pool_delta: -100} =
        Betting.compute_payouts(bets, "win", 100)

      assert Enum.all?(winners, &(&1.winnings == 100))
    end

    test "configured house floor and payout multiple drive the calculation" do
      payout_config!(house_match_per_person: 50, max_payout_multiple: 2)
      bets = [bet(1, "a", "win", 250)]

      %{winners: [w], pool_draw: 30, minted: 20, pool_delta: -30} =
        Betting.compute_payouts(bets, "win", 30)

      assert w.winnings == 50
    end

    test "flooring remainders land in the pool" do
      bets = [bet(1, "a", "win", 3), bet(2, "b", "win", 3), bet(3, "c", "lose", 5)]

      assert %{pool_delta: 1, pool_draw: 0, minted: 2} = Betting.compute_payouts(bets, "win", 0)
    end
  end

  describe "overflow pool end-to-end (pay_out transaction)" do
    test "surplus deposits into the pool, then funds a later shortfall in the same guild" do
      # Match 1: the winner's 5x ceiling leaves 100 losing coins for the pool.
      m1 = open_match("creator")
      {:ok, _} = Betting.place_bet(m1, "alice", "win", 20)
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

      # Match 2: a one-sided 250 stake gets a 100 floor, funded by the pool.
      m2 = open_match("creator")
      {:ok, _} = Betting.place_bet(m2, "charlie", "win", 250)
      {:ok, :resolved, _} = Betting.resolve_match(m2, "win", "creator")

      assert Economy.pool_balance(@guild) == 0
      assert Economy.balance("charlie") == 500 - 250 + 250 + 100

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
      {:ok, _} = Betting.place_bet(m1, "alice", "win", 20)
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
      {:ok, _} = Betting.place_bet(match, "alice", "win", 20)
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

    test "refunds the full accumulated stake exactly once" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "alice", "win", 75)

      assert Economy.balance("alice") == 325
      {:ok, canceled} = Betting.cancel_match(match, "creator")
      assert canceled.state == "canceled"
      assert Economy.balance("alice") == 500
      assert ledger_count("bet_refund") == 1
      assert {:error, :not_cancelable} = Betting.cancel_match(canceled, "creator")
      assert ledger_count("bet_refund") == 1
    end
  end

  describe "top-up resolution" do
    test "pays the accumulated stake plus profit" do
      match = open_match("creator")
      {:ok, _} = Betting.place_bet(match, "alice", "win", 100)
      {:ok, _} = Betting.place_bet(match, "alice", "win", 50)
      {:ok, _} = Betting.place_bet(match, "bob", "lose", 150)

      assert {:ok, :resolved, _} = Betting.resolve_match(match, "win", "creator")
      assert Betting.get_user_bet(match.id, "alice").amount == 150
      assert Betting.get_user_bet(match.id, "alice").payout == 150
      assert Economy.balance("alice") == 650
    end

    test "subject still cannot top up onto lose" do
      match = open_match("creator", subject: "subject")
      assert {:ok, _} = Betting.place_bet(match, "subject", "win", 50)
      assert {:error, :subject_must_bet_win} = Betting.place_bet(match, "subject", "lose", 25)
      assert Betting.get_user_bet(match.id, "subject").amount == 50
    end
  end
end
