defmodule Ddbm.EconomyTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.{Economy, Tokens}
  alias Ddbm.Economy.{Config, LedgerEntry}
  alias Ddbm.Discord.StreamSession

  @user "user-1"

  # Build a closed stream session struct (not persisted; award_stream_reward
  # only reads its fields and writes ledger entries keyed to the id).
  defp session(id, duration_seconds, opts \\ []) do
    ended_at = Keyword.get(opts, :ended_at, DateTime.utc_now() |> DateTime.truncate(:second))
    started_at = DateTime.add(ended_at, -duration_seconds, :second)

    %StreamSession{
      id: id,
      discord_id: Keyword.get(opts, :discord_id, @user),
      guild_id: "g1",
      started_at: started_at,
      ended_at: ended_at
    }
  end

  describe "balance/1" do
    test "is 0 for a user with no entries" do
      assert Economy.balance("nobody") == 0
    end

    test "sums signed amounts" do
      {:ok, _} = Economy.credit(@user, 100, "admin_adjust", "a")
      {:ok, _} = Economy.credit(@user, 50, "admin_adjust", "b")
      {:ok, _} = Economy.debit(@user, 30, "admin_adjust", "c")
      assert Economy.balance(@user) == 120
    end
  end

  describe "admin_adjust/4" do
    test "credits coins and persists normalized audit information" do
      assert {:ok, entry, 125} = Economy.admin_adjust(123, 125, 456, "  contest prize  ")

      assert entry.user_id == "123"
      assert entry.actor_id == "456"
      assert entry.note == "contest prize"
      assert entry.reason == "admin_adjust"
      assert entry.ref_id == nil
      assert Economy.balance("123") == 125
    end

    test "allows a covered debit and rejects a debit that would go negative" do
      assert {:ok, _entry, 100} = Economy.admin_adjust(@user, 100, "admin")

      assert {:ok, %LedgerEntry{amount: -60}, 40} =
               Economy.admin_adjust(@user, -60, "admin", "correction")

      assert {:error, :insufficient_balance} = Economy.admin_adjust(@user, -41, "admin")
      assert Economy.balance(@user) == 40
    end

    test "rejects zero and an absent actor with changesets" do
      assert {:error, %Ecto.Changeset{} = zero} = Economy.admin_adjust(@user, 0, "admin")
      assert "must be nonzero" in errors_on(zero).amount

      assert {:error, %Ecto.Changeset{} = actor} = Economy.admin_adjust(@user, 10, "  ")
      assert "can't be blank" in errors_on(actor).actor_id
      assert Economy.balance(@user) == 0
    end

    test "multiple nil-ref adjustments are allowed and listed newest first" do
      assert {:ok, first, _} = Economy.admin_adjust(@user, 10, "admin", "first")
      assert {:ok, second, _} = Economy.admin_adjust(@user, 20, "admin", "second")

      assert [listed_second, listed_first] = Economy.list_admin_adjustments(2)
      assert listed_second.id == second.id
      assert listed_first.id == first.id
    end
  end

  describe "ensure_starting_grant/1" do
    test "grants once and is idempotent" do
      assert {:ok, %LedgerEntry{}} = Economy.ensure_starting_grant(@user)
      assert Economy.balance(@user) == Config.starting_grant()

      assert {:ok, :already_granted} = Economy.ensure_starting_grant(@user)
      assert Economy.balance(@user) == Config.starting_grant()

      grants =
        LedgerEntry
        |> where([e], e.user_id == ^@user and e.reason == "starting_grant")
        |> Repo.all()

      assert length(grants) == 1
    end
  end

  describe "claim_daily/1" do
    test "lazily grants then claims, and rejects a second claim the same day" do
      assert {:ok, %LedgerEntry{}} = Economy.claim_daily(@user)
      assert Economy.balance(@user) == Config.starting_grant() + Config.daily_claim()
      assert Economy.daily_claimed?(@user)

      assert {:error, :already_claimed} = Economy.claim_daily(@user)
      # No extra coins minted on the rejected re-claim.
      assert Economy.balance(@user) == Config.starting_grant() + Config.daily_claim()

      claims =
        LedgerEntry
        |> where([e], e.user_id == ^@user and e.reason == "daily_claim")
        |> Repo.all()

      assert length(claims) == 1
    end
  end

  describe "debit/4" do
    test "fails with :insufficient_balance and writes nothing" do
      assert {:error, :insufficient_balance} = Economy.debit(@user, 100, "bet_stake", "bet-1")
      assert Economy.balance(@user) == 0
      assert Repo.aggregate(LedgerEntry, :count) == 0
    end

    test "succeeds when covered" do
      {:ok, _} = Economy.ensure_starting_grant(@user)
      assert {:ok, %LedgerEntry{amount: -100}} = Economy.debit(@user, 100, "bet_stake", "bet-1")
      assert Economy.balance(@user) == Config.starting_grant() - 100
    end
  end

  describe "award_stream_reward/1" do
    test "nothing for a session below the minimum duration" do
      assert {:ok, :below_minimum} = Economy.award_stream_reward(session(1, 500))
      assert Economy.balance(@user) == 0
    end

    test "nothing for a still-open session" do
      open = %{session(1, 1000) | ended_at: nil}
      assert {:ok, :session_open} = Economy.award_stream_reward(open)
    end

    test "past the minimum but under one full block mints nothing (not :capped)" do
      # 700s clears the 600s minimum but div(700, 900) == 0.
      assert {:ok, :no_full_interval} = Economy.award_stream_reward(session(1, 700))
      assert Economy.balance(@user) == 0
    end

    test "rounds down to 15-minute blocks" do
      # 2000s -> 2 blocks -> 2 * per_15_min
      assert {:ok, %LedgerEntry{amount: amount}} = Economy.award_stream_reward(session(1, 2000))
      assert amount == 2 * Config.stream_reward_per_15_min()
    end

    test "is idempotent per session" do
      assert {:ok, %LedgerEntry{}} = Economy.award_stream_reward(session(7, 2000))
      before = Economy.balance(@user)
      assert {:ok, :already_awarded} = Economy.award_stream_reward(session(7, 2000))
      assert Economy.balance(@user) == before
    end

    test "clamps to the daily cap" do
      # Pre-load stream rewards near the cap.
      near = Config.stream_reward_daily_cap() - Config.stream_reward_per_15_min()
      {:ok, _} = Economy.credit(@user, near, "stream_reward", "prior")

      # A fresh long session would earn a lot, but only the remaining headroom
      # (one block) may be minted.
      assert {:ok, %LedgerEntry{amount: amount}} =
               Economy.award_stream_reward(session(100, 100_000))

      assert amount == Config.stream_reward_per_15_min()
      assert Economy.balance(@user) == Config.stream_reward_daily_cap()

      # Once at the cap, further sessions mint nothing.
      assert {:ok, :capped} = Economy.award_stream_reward(session(101, 100_000))
      assert Economy.balance(@user) == Config.stream_reward_daily_cap()
    end
  end

  describe "pool_user_id/1 and pool_balance/2" do
    test "derives the pseudo-user id from the guild id (string or integer)" do
      assert Economy.pool_user_id("g1") == "pool:g1"
      assert Economy.pool_user_id(42) == "pool:42"
    end

    test "sums the pool's ledger entries per guild" do
      assert Economy.pool_balance("g1") == 0

      {:ok, _} = Economy.credit(Economy.pool_user_id("g1"), 100, "pool_deposit", "match:1")
      {:ok, _} = Economy.credit(Economy.pool_user_id("g2"), 30, "pool_deposit", "match:2")
      {:ok, _} = Economy.debit(Economy.pool_user_id("g1"), 40, "pool_withdrawal", "match:3")

      assert Economy.pool_balance("g1") == 60
      assert Economy.pool_balance("g2") == 30
    end

    test "pool entries are idempotent per match ref" do
      pool = Economy.pool_user_id("g1")
      {:ok, _} = Economy.credit(pool, 100, "pool_deposit", "match:1")
      assert {:error, %Ecto.Changeset{}} = Economy.credit(pool, 100, "pool_deposit", "match:1")
      assert Economy.pool_balance("g1") == 100
    end
  end

  describe "coin_leaderboard/1 and betting_pl_by_user/0" do
    test "excludes pool pseudo-users" do
      {:ok, _} = Economy.credit("human", 100, "admin_adjust", "a")
      {:ok, _} = Economy.credit(Economy.pool_user_id("g1"), 9_999, "pool_deposit", "match:1")
      # Even bet-reason entries under a pool user must stay out of the P/L map.
      {:ok, _} = Economy.credit(Economy.pool_user_id("g1"), 10, "bet_payout", "weird")
      {:ok, _} = Economy.debit("human", 50, "bet_stake", "bet-1")

      board = Economy.coin_leaderboard()
      assert Enum.map(board, & &1.user_id) == ["human"]

      pl = Economy.betting_pl_by_user()
      assert Map.keys(pl) == ["human"]
    end

    test "ranks balances high-to-low and sums betting P/L by user" do
      {:ok, _} = Economy.credit("rich", 300, "admin_adjust", "a")
      {:ok, _} = Economy.credit("mid", 200, "admin_adjust", "a")
      {:ok, _} = Economy.credit("poor", 100, "admin_adjust", "a")

      # Betting movements: net +50 for "rich" (staked 100, paid 150),
      # net -100 for "poor" (staked 100, lost).
      {:ok, _} = Economy.credit("rich", 100, "admin_adjust", "seed")
      {:ok, _} = Economy.debit("rich", 100, "bet_stake", "bet-1")
      {:ok, _} = Economy.credit("rich", 150, "bet_payout", "bet-1")
      {:ok, _} = Economy.credit("poor", 100, "admin_adjust", "seed")
      {:ok, _} = Economy.debit("poor", 100, "bet_stake", "bet-2")

      board = Economy.coin_leaderboard()
      assert Enum.map(board, & &1.user_id) |> Enum.take(3) == ["rich", "mid", "poor"]

      pl = Economy.betting_pl_by_user()
      assert pl["rich"] == 50
      assert pl["poor"] == -100
      # Users with no bet entries are absent from the P/L map.
      refute Map.has_key?(pl, "mid")
    end
  end

  describe "day_ref/1 and economy-day boundary" do
    test "the ref flips at 09:00 UTC" do
      before = ~U[2026-01-01 08:59:59Z]
      later = ~U[2026-01-01 09:00:00Z]

      assert Economy.day_ref(before) == "2025-12-31"
      assert Economy.day_ref(later) == "2026-01-01"
    end

    test "the economy week flips on Monday at 09:00 UTC" do
      assert Tokens.beginning_of_week(~U[2026-01-05 08:59:59Z]) ==
               ~U[2025-12-29 09:00:00Z]

      assert Tokens.beginning_of_week(~U[2026-01-05 09:00:00Z]) ==
               ~U[2026-01-05 09:00:00Z]
    end

    test "moving the boundary produces the intended shortened cutover day" do
      # A deployment between 09:00 and the former 11:00 boundary immediately
      # enters the new economy day; no second ref is created later at 11:00.
      assert Economy.day_ref(~U[2026-01-01 09:30:00Z]) == "2026-01-01"
      assert Economy.day_ref(~U[2026-01-01 11:30:00Z]) == "2026-01-01"
    end
  end
end
