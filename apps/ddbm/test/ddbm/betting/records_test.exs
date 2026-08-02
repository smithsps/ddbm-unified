defmodule Ddbm.Betting.RecordsTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting.{Bet, Match, RecordHolder, Records}

  @guild "records-guild"

  test "only authoritative Riot League settlements participate" do
    insert_pick("100", 1, :won)
    insert_pick("100", 2, :won, type: "prop")
    insert_pick("100", 3, :won, resolved_by: "admin")
    insert_pick("100", 4, :won, riot_match_id: nil)

    records = Records.calculate(@guild)
    assert records["high_roller"].user_id == "100"
    assert records["high_roller"].metric == 10
    refute Map.has_key?(records, "oracle")
    refute Map.has_key?(records, "hot_hand")
  end

  test "oracle uses the latest ten picks and requires at least five" do
    # Older losses do not dilute the rolling window.
    for sequence <- 1..5, do: insert_pick("200", sequence, :lost)
    for sequence <- 6..15, do: insert_pick("200", sequence, :won)
    for sequence <- 20..23, do: insert_pick("100", sequence, :won)

    assert %{user_id: "200", metric: 10_000, details: details} =
             Records.calculate(@guild)["oracle"]

    assert details["recent_wins"] == 10
    assert details["recent_picks"] == 10
    assert details["eligible_picks"] == 15
  end

  test "hot hand is the active streak and high roller is eligible net profit" do
    insert_pick("100", 1, :won, payout: 100)
    insert_pick("100", 2, :won, payout: 100)
    insert_pick("100", 3, :lost, amount: 500)

    insert_pick("200", 1, :lost, amount: 20)
    insert_pick("200", 2, :won, payout: 30)
    insert_pick("200", 3, :won, payout: 30)

    records = Records.calculate(@guild)
    assert records["hot_hand"].user_id == "200"
    assert records["hot_hand"].metric == 2
    assert records["high_roller"].user_id == "200"
    assert records["high_roller"].metric == 40
  end

  test "ties use eligible accuracy, pick count, net profit, then lower Discord id" do
    # Identical primary metrics and all secondary metrics; lower id is stable.
    for user <- ["20", "10"] do
      insert_pick(user, 1, :lost, amount: 10)
      insert_pick(user, 2, :won, payout: 10)
      insert_pick(user, 3, :won, payout: 10)
      insert_pick(user, 4, :won, payout: 10)
      insert_pick(user, 5, :won, payout: 10)
    end

    assert Records.calculate(@guild)["oracle"].user_id == "10"
    assert Records.calculate(@guild)["hot_hand"].user_id == "10"
    assert Records.calculate(@guild)["high_roller"].user_id == "10"
  end

  test "eligible accuracy breaks a tied primary metric" do
    insert_results("100", [:lost, :lost, :won, :won])
    insert_results("200", [:lost, :won, :won])

    assert Records.calculate(@guild)["hot_hand"].user_id == "200"
  end

  test "eligible pick count breaks tied primary and accuracy metrics" do
    insert_results("100", [:lost, :lost, :won, :won])
    insert_results("200", [:won, :lost, :lost, :lost, :won, :won])

    assert Records.calculate(@guild)["hot_hand"].user_id == "200"
  end

  test "eligible net profit breaks tied primary, accuracy, and pick counts" do
    insert_results("100", [:lost, :lost, :won, :won])
    insert_results("200", [:lost, :lost, :won, :won], payout: 20)

    assert Records.calculate(@guild)["hot_hand"].user_id == "200"
  end

  test "recalculation persists transfers without losing role reconciliation state" do
    for sequence <- 1..5, do: insert_pick("100", sequence, :won)

    changes = Records.recalculate(@guild)
    assert %{previous_user_id: nil} = Enum.find(changes, &(&1.record == "oracle"))

    holder = Repo.get_by!(RecordHolder, guild_id: @guild, record: "oracle")
    assert holder.user_id == "100"
    {:ok, holder} = Records.mark_role_reconciled(holder)
    assert holder.discord_role_user_id == "100"

    for sequence <- 10..14, do: insert_pick("50", sequence, :won, payout: 20)

    changes = Records.recalculate(@guild)

    assert %{previous_user_id: "100", holder: transferred} =
             Enum.find(changes, &(&1.record == "oracle"))

    assert transferred.user_id == "50"
    assert transferred.discord_role_user_id == "100"
  end

  test "recalculation deactivates a holder who no longer meets the minimum" do
    insert_results("100", [:won, :won])
    Records.recalculate(@guild)

    holder = Repo.get_by!(RecordHolder, guild_id: @guild, record: "hot_hand")
    {:ok, _holder} = Records.mark_role_reconciled(holder)

    insert_pick("100", 3, :lost)
    Records.recalculate(@guild)

    refute Enum.any?(Records.list_holders(@guild), &(&1.record == "hot_hand"))
    state = Repo.get_by!(RecordHolder, guild_id: @guild, record: "hot_hand")
    refute state.active
    assert state.discord_role_user_id == "100"
  end

  defp insert_pick(user_id, sequence, result, opts \\ []) do
    ended_at = DateTime.add(~U[2026-01-01 00:00:00Z], sequence, :second)

    match =
      Repo.insert!(%Match{
        guild_id: @guild,
        title: "Match #{sequence} for #{user_id}",
        created_by: "system",
        state: "resolved",
        outcome: "win",
        locks_at: ended_at,
        game_ended_at: ended_at,
        type: Keyword.get(opts, :type, "league"),
        riot_match_id: Keyword.get(opts, :riot_match_id, "riot-#{user_id}-#{sequence}"),
        resolved_by: Keyword.get(opts, :resolved_by, "system")
      })

    Repo.insert!(%Bet{
      match_id: match.id,
      user_id: user_id,
      side: if(result == :won, do: "win", else: "lose"),
      amount: Keyword.get(opts, :amount, 10),
      payout: if(result == :won, do: Keyword.get(opts, :payout, 10), else: 0),
      status: Atom.to_string(result)
    })
  end

  defp insert_results(user_id, results, opts \\ []) do
    results
    |> Enum.with_index(1)
    |> Enum.each(fn {result, sequence} -> insert_pick(user_id, sequence, result, opts) end)
  end
end
