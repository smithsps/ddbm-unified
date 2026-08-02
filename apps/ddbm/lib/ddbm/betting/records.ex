defmodule Ddbm.Betting.Records do
  @moduledoc """
  Calculates and persists the three authoritative Riot betting records.

  Only settled League markets with a Riot match id and `resolved_by ==
  "system"` participate. This deliberately excludes props and manual/admin
  resolutions from every metric, including profit.
  """

  import Ecto.Query, warn: false

  alias Ddbm.Betting.{Bet, Match, RecordHolder}
  alias Ddbm.Repo

  @records ~w(oracle hot_hand high_roller)

  @doc "The record identifiers in their display order."
  def records, do: @records

  @doc "Returns true when a match is eligible to affect the records."
  def eligible_match?(%Match{} = match) do
    match.state == "resolved" and match.type == "league" and
      is_binary(match.riot_match_id) and match.riot_match_id != "" and
      match.resolved_by == "system"
  end

  def eligible_match?(_), do: false

  @doc "Returns true when the stored match is eligible to affect the records."
  def eligible_match_id?(match_id) do
    Match
    |> where([m], m.id == ^match_id)
    |> where(
      [m],
      m.state == "resolved" and m.type == "league" and m.resolved_by == "system" and
        not is_nil(m.riot_match_id) and m.riot_match_id != ""
    )
    |> Repo.exists?()
  end

  @doc "Calculates the current qualifying holder for each populated record."
  def calculate(guild_id) do
    guild_id
    |> eligible_picks()
    |> Enum.group_by(& &1.user_id)
    |> Enum.map(fn {user_id, picks} -> stats(user_id, picks) end)
    |> then(fn candidates ->
      %{}
      |> maybe_put("oracle", best(candidates, "oracle"))
      |> maybe_put("hot_hand", best(candidates, "hot_hand"))
      |> maybe_put("high_roller", best(candidates, "high_roller"))
    end)
  end

  @doc "Lists persisted holders in stable display order."
  def list_holders(guild_id) do
    guild_id
    |> list_role_states()
    |> Enum.filter(& &1.active)
  end

  @doc "Lists all persisted record role states, including inactive holders pending removal."
  def list_role_states(guild_id) do
    order = Map.new(Enum.with_index(@records))

    RecordHolder
    |> where([h], h.guild_id == ^to_string(guild_id))
    |> Repo.all()
    |> Enum.sort_by(&Map.fetch!(order, &1.record))
  end

  @doc "Recomputes and atomically upserts holders, returning changed records."
  def recalculate(guild_id) do
    guild_id = to_string(guild_id)
    desired = calculate(guild_id)

    Repo.transaction(fn ->
      existing = Map.new(list_holders(guild_id), &{&1.record, &1})

      Enum.map(@records, fn record ->
        old = Map.get(existing, record)

        case Map.get(desired, record) do
          nil -> deactivate_holder(old)
          candidate -> persist_candidate(guild_id, record, candidate, old)
        end
      end)
      |> Enum.reject(&is_nil/1)
    end)
    |> case do
      {:ok, changes} -> changes
      {:error, reason} -> raise "could not recalculate betting records: #{inspect(reason)}"
    end
  end

  @doc "Marks a holder's Discord role as reconciled after the API calls succeed."
  def mark_role_reconciled(%RecordHolder{} = holder, user_id \\ :current) do
    role_user_id = if user_id == :current, do: holder.user_id, else: user_id

    holder
    |> RecordHolder.changeset(%{discord_role_user_id: role_user_id})
    |> Repo.update()
  end

  defp persist_candidate(guild_id, record, candidate, old) do
    holder = upsert_holder(guild_id, record, candidate)

    if is_nil(old) or old.user_id != holder.user_id do
      %{record: record, previous_user_id: old && old.user_id, holder: holder}
    end
  end

  defp deactivate_holder(nil), do: nil

  defp deactivate_holder(%RecordHolder{} = holder) do
    holder = holder |> RecordHolder.changeset(%{active: false}) |> Repo.update!()
    %{record: holder.record, previous_user_id: holder.user_id, holder: holder}
  end

  defp eligible_picks(guild_id) do
    Bet
    |> join(:inner, [b], m in Match, on: b.match_id == m.id)
    |> where([b, m], m.guild_id == ^to_string(guild_id))
    |> where(
      [b, m],
      m.state == "resolved" and m.type == "league" and m.resolved_by == "system" and
        not is_nil(m.riot_match_id) and m.riot_match_id != ""
    )
    |> where([b, _m], b.status in ["won", "lost"])
    |> select([b, m], %{
      user_id: b.user_id,
      won: b.status == "won",
      amount: b.amount,
      payout: b.payout,
      match_id: m.id,
      game_ended_at: m.game_ended_at,
      resolved_at: m.updated_at
    })
    |> Repo.all()
  end

  defp stats(user_id, picks) do
    newest = Enum.sort(picks, &newer?/2)
    wins = Enum.count(newest, & &1.won)
    pick_count = length(newest)
    recent = Enum.take(newest, 10)
    recent_wins = Enum.count(recent, & &1.won)
    streak = newest |> Enum.take_while(& &1.won) |> length()

    net_profit =
      Enum.reduce(newest, 0, fn pick, total ->
        total + if(pick.won, do: pick.payout || 0, else: -pick.amount)
      end)

    %{
      user_id: user_id,
      wins: wins,
      picks: pick_count,
      recent_wins: recent_wins,
      recent_picks: length(recent),
      streak: streak,
      net_profit: net_profit
    }
  end

  defp newer?(left, right) do
    case DateTime.compare(
           left.game_ended_at || left.resolved_at,
           right.game_ended_at || right.resolved_at
         ) do
      :gt -> true
      :lt -> false
      :eq -> left.match_id >= right.match_id
    end
  end

  defp best(candidates, "oracle") do
    candidates
    |> Enum.filter(&(&1.recent_picks >= 5))
    |> choose(fn a, b ->
      ratio_order(a.recent_wins, a.recent_picks, b.recent_wins, b.recent_picks)
    end)
    |> candidate("oracle")
  end

  defp best(candidates, "hot_hand") do
    candidates
    |> Enum.filter(&(&1.streak >= 2))
    |> choose(fn a, b -> compare(a.streak, b.streak) end)
    |> candidate("hot_hand")
  end

  defp best(candidates, "high_roller") do
    candidates
    |> Enum.filter(&(&1.net_profit > 0))
    |> choose(fn a, b -> compare(a.net_profit, b.net_profit) end)
    |> candidate("high_roller")
  end

  defp choose([], _primary), do: nil

  defp choose(candidates, primary) do
    Enum.reduce(candidates, fn candidate, current ->
      if better?(candidate, current, primary), do: candidate, else: current
    end)
  end

  defp better?(candidate, current, primary) do
    comparisons = [
      primary.(candidate, current),
      ratio_order(candidate.wins, candidate.picks, current.wins, current.picks),
      compare(candidate.picks, current.picks),
      compare(candidate.net_profit, current.net_profit),
      id_order(candidate.user_id, current.user_id)
    ]

    Enum.find(comparisons, :eq, &(&1 != :eq)) == :gt
  end

  defp candidate(nil, _record), do: nil

  defp candidate(stats, record) do
    metric =
      case record do
        "oracle" -> div(stats.recent_wins * 10_000, stats.recent_picks)
        "hot_hand" -> stats.streak
        "high_roller" -> stats.net_profit
      end

    %{
      user_id: stats.user_id,
      metric: metric,
      details: %{
        "eligible_wins" => stats.wins,
        "eligible_picks" => stats.picks,
        "eligible_net_profit" => stats.net_profit,
        "recent_wins" => stats.recent_wins,
        "recent_picks" => stats.recent_picks,
        "active_streak" => stats.streak
      }
    }
  end

  defp upsert_holder(guild_id, record, candidate) do
    attrs = Map.merge(candidate, %{guild_id: guild_id, record: record})

    %RecordHolder{}
    |> RecordHolder.changeset(attrs)
    |> Repo.insert!(
      on_conflict: [
        set: [
          user_id: candidate.user_id,
          active: true,
          metric: candidate.metric,
          details: candidate.details,
          updated_at: DateTime.utc_now() |> DateTime.truncate(:second)
        ]
      ],
      conflict_target: [:guild_id, :record],
      returning: true
    )
  end

  defp maybe_put(map, _record, nil), do: map
  defp maybe_put(map, record, candidate), do: Map.put(map, record, candidate)

  defp ratio_order(a_num, a_den, b_num, b_den),
    do: compare(a_num * b_den, b_num * a_den)

  defp compare(a, b) when a > b, do: :gt
  defp compare(a, b) when a < b, do: :lt
  defp compare(_a, _b), do: :eq

  # Lower Discord snowflakes win the final tie for long-term stability.
  defp id_order(a, b) do
    case compare(id_key(b), id_key(a)) do
      :gt -> :gt
      :lt -> :lt
      :eq -> :eq
    end
  end

  defp id_key(id) do
    case Integer.parse(to_string(id)) do
      {number, ""} -> {0, number}
      _ -> {1, to_string(id)}
    end
  end
end
