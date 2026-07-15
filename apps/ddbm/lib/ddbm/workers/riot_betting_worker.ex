defmodule Ddbm.Workers.RiotBettingWorker do
  @moduledoc """
  Oban cron worker (every minute, queue `:betting`) driving Riot auto-betting
  end-to-end against the lolstats-friends API:

  1. **Auto-open** — for each live game in an allowlisted queue that contains
     linked friends on a single team, open an auto match (deduped on
     `riot_game_id`; friends on *opposite* teams are skipped).
  2. **End detection** — a watched game id disappearing from the feed flips the
     match to `awaiting_result`. Skipped when the feed is stale (older than
     ~3 minutes): a down sensor must not read as "all games ended".
  3. **Result poll** — awaiting matches poll the result endpoint: a normal
     result system-resolves (winners paid), a remake cancels + refunds, and a
     result that never arrives within `auto_result_timeout_minutes` marks the
     match abandoned and asks for manual resolution.

  No-ops entirely unless `Ddbm.Lolstats.Client` is configured and
  `:riot_betting_guild_id` is set. `max_attempts: 1` — the next cron tick is
  the retry, and all persistence is idempotent (DB unique indexes).
  """

  use Oban.Worker, queue: :betting, max_attempts: 1

  require Logger

  alias Ddbm.Betting
  alias Ddbm.Economy.Config
  alias Ddbm.Lolstats
  alias Ddbm.Lolstats.Client
  alias Ddbm.Lolstats.RiotLink

  @stale_feed_seconds 180
  @remake_max_duration_seconds 300

  @impl Oban.Worker
  def perform(%Oban.Job{}) do
    guild_id = Application.get_env(:ddbm, :riot_betting_guild_id)

    if Client.configured?() and not is_nil(guild_id) do
      tick(to_string(guild_id))
    else
      :ok
    end
  end

  @doc "Runs one full poll cycle for the given guild. Exposed for tests."
  def tick(guild_id) do
    case Client.live_games() do
      {:ok, feed} ->
        games = Map.get(feed, "games") || []

        open_new_matches(guild_id, games)

        if feed_fresh?(feed) do
          detect_ended_games(games)
        end

        poll_results()
        :ok

      {:error, reason} ->
        Logger.warning("RiotBettingWorker: live feed unavailable: #{inspect(reason)}")
        :ok
    end
  end

  ## Auto-open

  defp open_new_matches(guild_id, games) do
    eligible = Enum.filter(games, &(Map.get(&1, "queue_id") in allowed_queues()))

    existing =
      eligible
      |> Enum.map(&game_id/1)
      |> Betting.existing_riot_game_ids()

    puuid_index = Lolstats.puuid_index()

    eligible
    |> Enum.reject(&MapSet.member?(existing, game_id(&1)))
    |> Enum.each(&maybe_open_match(guild_id, &1, puuid_index))
  end

  defp maybe_open_match(guild_id, game, puuid_index) do
    linked =
      game
      |> Map.get("players", [])
      |> Enum.flat_map(fn player ->
        case Map.get(puuid_index, Map.get(player, "puuid")) do
          nil -> []
          link -> [{player, link}]
        end
      end)

    teams =
      linked |> Enum.map(fn {player, _link} -> Map.get(player, "team_id") end) |> Enum.uniq()

    cond do
      linked == [] ->
        :ok

      length(teams) > 1 ->
        # Linked friends on opposite teams: no sensible subject, skip the game.
        Logger.info(
          "RiotBettingWorker: skipping game #{game_id(game)} (linked friends on both teams)"
        )

        :ok

      true ->
        subject =
          linked
          |> Enum.map(fn {_player, link} -> link end)
          |> Enum.uniq_by(& &1.id)
          |> Enum.min_by(& &1.display_name)

        open_match_for(guild_id, game, subject)
    end
  end

  defp open_match_for(guild_id, game, %RiotLink{} = subject) do
    attrs = %{
      guild_id: guild_id,
      title: "Will #{subject.display_name} win? (League)",
      subject_discord_id: subject.discord_user_id,
      riot_game_id: game_id(game),
      riot_platform_id: Map.get(game, "platform_id"),
      riot_match_id: Map.get(game, "riot_match_id")
    }

    case Betting.open_auto_match(attrs) do
      {:ok, match} ->
        Logger.info("RiotBettingWorker: opened auto match ##{match.id} for game #{game_id(game)}")

      {:error, :duplicate_game} ->
        :ok

      {:error, reason} ->
        Logger.warning(
          "RiotBettingWorker: could not open match for game #{game_id(game)}: #{inspect(reason)}"
        )
    end
  end

  ## End detection

  defp detect_ended_games(games) do
    live_ids = games |> Enum.map(&game_id/1) |> MapSet.new()

    Betting.list_auto_pending_matches()
    |> Enum.filter(&(&1.auto_status == "watching"))
    |> Enum.reject(&MapSet.member?(live_ids, &1.riot_game_id))
    |> Enum.each(fn match ->
      case Betting.mark_game_ended(match, DateTime.utc_now()) do
        {:ok, _} ->
          Logger.info("RiotBettingWorker: game ended for match ##{match.id}, awaiting result")

        {:error, reason} ->
          Logger.warning(
            "RiotBettingWorker: could not mark match ##{match.id} ended: #{inspect(reason)}"
          )
      end
    end)
  end

  ## Result polling

  defp poll_results do
    Betting.list_auto_pending_matches()
    |> Enum.filter(&(&1.auto_status == "awaiting_result"))
    |> Enum.each(&poll_result/1)
  end

  defp poll_result(match) do
    case Client.match_result(match.riot_match_id) do
      {:ok, result} ->
        handle_result(match, result)

      {:error, :not_found} ->
        maybe_abandon(match)

      {:error, reason} ->
        Logger.warning(
          "RiotBettingWorker: result fetch failed for match ##{match.id}: #{inspect(reason)}"
        )
    end
  end

  defp handle_result(match, result) do
    if remake?(result) do
      case Betting.system_cancel_match(match) do
        {:ok, _} ->
          Logger.info("RiotBettingWorker: remake — canceled match ##{match.id}, bets refunded")

        {:error, reason} ->
          Logger.warning(
            "RiotBettingWorker: could not cancel remake match ##{match.id}: #{inspect(reason)}"
          )
      end
    else
      resolve_from_result(match, result)
    end
  end

  defp remake?(result) do
    Map.get(result, "remake") == true or
      (Map.get(result, "game_duration_seconds") || 0) < @remake_max_duration_seconds
  end

  defp resolve_from_result(match, result) do
    case subject_outcome(match, result) do
      nil ->
        # The subject's accounts are missing from the scoreboard (link edited
        # since open?); leave the match for the abandon timeout.
        Logger.warning(
          "RiotBettingWorker: no subject participant in result for match ##{match.id}"
        )

      outcome ->
        case Betting.system_resolve_match(match, outcome) do
          {:ok, :resolved, _} ->
            Logger.info("RiotBettingWorker: resolved match ##{match.id} #{outcome}")

          {:error, reason} ->
            Logger.warning(
              "RiotBettingWorker: could not resolve match ##{match.id}: #{inspect(reason)}"
            )
        end
    end
  end

  # Maps the stored subject back to their puuids and reads win/lose off their
  # scoreboard row. Returns "win" | "lose" | nil.
  defp subject_outcome(match, result) do
    with %RiotLink{} = link <- Lolstats.get_link_by_discord_id(match.subject_discord_id),
         puuids = RiotLink.puuid_list(link),
         %{} = participant <-
           result
           |> Map.get("participants", [])
           |> Enum.find(&(Map.get(&1, "puuid") in puuids)) do
      if Map.get(participant, "win"), do: "win", else: "lose"
    else
      _ -> nil
    end
  end

  defp maybe_abandon(match) do
    timeout_minutes = Config.auto_result_timeout_minutes()

    overdue? =
      match.game_ended_at != nil and
        DateTime.diff(DateTime.utc_now(), match.game_ended_at, :minute) >= timeout_minutes

    if overdue? do
      case Betting.mark_abandoned(match) do
        {:ok, _} ->
          Logger.warning("RiotBettingWorker: abandoned match ##{match.id} (no result arrived)")

        {:error, reason} ->
          Logger.warning(
            "RiotBettingWorker: could not abandon match ##{match.id}: #{inspect(reason)}"
          )
      end
    else
      :ok
    end
  end

  ## Feed helpers

  defp feed_fresh?(feed) do
    with updated_at when is_binary(updated_at) <- Map.get(feed, "updated_at"),
         {:ok, dt, _offset} <- DateTime.from_iso8601(updated_at) do
      DateTime.diff(DateTime.utc_now(), dt, :second) <= @stale_feed_seconds
    else
      _ -> false
    end
  end

  defp game_id(game), do: to_string(Map.get(game, "game_id"))

  defp allowed_queues do
    Application.get_env(:ddbm, :riot_betting_queues, [420, 440, 400, 490])
  end
end
