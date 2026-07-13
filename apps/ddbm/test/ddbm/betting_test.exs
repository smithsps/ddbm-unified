defmodule Ddbm.BettingTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting
  alias Ddbm.Betting.Bet
  alias Ddbm.Economy
  alias Ddbm.Economy.LedgerEntry

  @guild "g1"

  defp open_match(creator, opts \\ []) do
    {:ok, match} =
      Betting.open_match(%{
        guild_id: @guild,
        title: Keyword.get(opts, :title, "Will they win?"),
        created_by: creator,
        subject_discord_id: Keyword.get(opts, :subject),
        locks_in_minutes: Keyword.get(opts, :locks_in_minutes)
      })

    match
  end

  defp ledger_count(reason) do
    LedgerEntry |> where([e], e.reason == ^reason) |> Repo.aggregate(:count)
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
