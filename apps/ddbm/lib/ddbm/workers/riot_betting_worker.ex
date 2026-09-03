defmodule Ddbm.Workers.RiotBettingWorker do
  @moduledoc "Direct Riot polling for automatic discovery, tracking, and settlement."

  use Oban.Worker,
    queue: :betting,
    max_attempts: 1,
    unique: [period: 90, states: [:available, :scheduled, :executing]]

  require Logger

  alias Ddbm.{Betting, Riot}
  alias Ddbm.Economy.Config, as: EconomyConfig
  alias Ddbm.Riot.Client
  alias Ddbm.Riot.Config, as: RiotConfig

  @remake_seconds 300
  @warning_key {__MODULE__, :missing_key_warning}

  @impl Oban.Worker
  def timeout(_job), do: :timer.minutes(2)

  @impl Oban.Worker
  def perform(%Oban.Job{}) do
    guild_id = Application.get_env(:ddbm, :riot_betting_guild_id)

    cond do
      not Client.configured?() -> warn_missing_key_once()
      is_nil(guild_id) -> :ok
      true -> tick(to_string(guild_id))
    end
  end

  @doc "Runs one non-blocking priority-ordered Riot polling cycle."
  def tick(guild_id) do
    if Client.configured?() do
      settle_due_results()
      search_due_manual_matches()
      track_due_live_matches()
      discover_due_accounts(guild_id)
    end

    :ok
  end

  ## Settlement (highest priority)

  defp settle_due_results do
    Betting.list_due_riot_matches("awaiting_result")
    |> Enum.each(&settle_match/1)
  end

  defp settle_match(match) do
    case fetch_result(match) do
      {:ok, result} ->
        handle_result(match, result)

      {:error, :not_found} ->
        reschedule_result_or_abandon(match)

      {:error, {:rate_limited, ms}} ->
        defer_match(match, ms)

      {:error, reason} ->
        Logger.warning("Riot result fetch failed for match ##{match.id}: #{inspect(reason)}")
        Betting.schedule_riot_poll(match, RiotConfig.result_poll_seconds())
    end
  end

  defp fetch_result(match) do
    case match.riot_regional_route || Riot.regional_route(match.riot_platform_id) do
      nil -> {:error, :missing_regional_route}
      route -> Client.match(match.riot_match_id, route)
    end
  end

  defp handle_result(match, result) do
    if remake?(result) do
      case Betting.system_cancel_match(match) do
        {:ok, _} ->
          Logger.info("Riot remake canceled match ##{match.id}; bets refunded")

        {:error, reason} ->
          Logger.warning("Could not cancel remake ##{match.id}: #{inspect(reason)}")
      end
    else
      case Enum.find(result.participants, &(&1.puuid in result_subject_puuids(match))) do
        nil ->
          reschedule_result_or_abandon(match)

        participant ->
          outcome = if participant.win, do: "win", else: "lose"

          case Betting.system_resolve_match(match, outcome) do
            {:ok, :resolved, _} ->
              Logger.info("Resolved Riot match ##{match.id} #{outcome}")

            {:error, reason} ->
              Logger.warning("Could not resolve match ##{match.id}: #{inspect(reason)}")
          end
      end
    end
  end

  defp remake?(%{duration_seconds: duration}),
    do: not is_integer(duration) or duration < @remake_seconds

  defp result_subject_puuids(match) do
    represented_puuids =
      case match.subjects do
        %Ecto.Association.NotLoaded{} -> []
        subjects -> Enum.map(subjects, & &1.puuid)
      end

    legacy_puuids =
      if is_nil(match.game_started_at) do
        match.subject_discord_id
        |> Riot.accounts_for_subject()
        |> Enum.map(& &1.puuid)
      else
        []
      end

    [match.subject_puuid | represented_puuids ++ legacy_puuids]
    |> Enum.filter(&(is_binary(&1) and &1 != ""))
    |> Enum.uniq()
  end

  ## Manual Match-v5 history

  defp search_due_manual_matches do
    now = DateTime.utc_now()

    Betting.list_due_riot_matches("searching", now)
    |> Enum.filter(&(DateTime.compare(&1.locks_at, now) != :gt))
    |> Enum.each(&search_manual_match/1)
  end

  defp search_manual_match(match) do
    since =
      DateTime.add(
        match.inserted_at,
        -EconomyConfig.tracked_game_grace_minutes() * 60,
        :second
      )

    result =
      match.subject_discord_id
      |> Riot.accounts_for_subject()
      |> Enum.reduce_while({:ok, []}, fn account, {:ok, candidates} ->
        case manual_candidates(account, since, match) do
          {:ok, found} -> {:cont, {:ok, found ++ candidates}}
          {:error, reason} -> {:halt, {:error, reason}}
        end
      end)

    case result do
      {:error, {:rate_limited, ms}} ->
        defer_match(match, ms)

      {:error, reason} ->
        Logger.warning("Riot history search failed for match ##{match.id}: #{inspect(reason)}")
        Betting.schedule_riot_poll(match, RiotConfig.history_poll_seconds())

      {:ok, []} ->
        reschedule_search_or_abandon(match)

      {:ok, candidates} ->
        candidates
        |> Enum.uniq_by(&elem(&1, 0).match_id)
        |> Enum.min_by(&manual_sort_key/1)
        |> attach_manual(match)
    end
  end

  defp manual_candidates(account, since, match) do
    with {:ok, ids} <- Client.match_ids(account.puuid, account.regional_route, since),
         result <- fetch_candidate_details(ids, account, match) do
      result
    end
  end

  defp fetch_candidate_details(ids, account, match) do
    ids
    |> Enum.reduce_while({:ok, []}, fn id, {:ok, candidates} ->
      case Client.match(id, account.regional_route) do
        {:ok, detail} ->
          if eligible_manual?(detail, match),
            do: {:cont, {:ok, [{detail, account} | candidates]}},
            else: {:cont, {:ok, candidates}}

        {:error, :not_found} ->
          {:cont, {:ok, candidates}}

        {:error, reason} ->
          {:halt, {:error, reason}}
      end
    end)
  end

  defp eligible_manual?(detail, match) do
    is_struct(detail.started_at, DateTime) and is_struct(detail.ended_at, DateTime) and
      DateTime.compare(detail.ended_at, match.inserted_at) == :gt
  end

  defp manual_sort_key({detail, _account}),
    do: {DateTime.to_unix(detail.ended_at), detail.match_id}

  defp attach_manual({detail, account}, match), do: attach_manual(match, {detail, account})

  defp attach_manual(match, {detail, account}) do
    deadline = DateTime.add(detail.started_at, 300, :second)

    if DateTime.compare(match.locks_at, deadline) == :gt do
      Betting.system_cancel_match(match)
    else
      attrs = %{
        riot_game_id: detail.game_id || detail.match_id,
        riot_platform_id: detail.platform_id || account.platform_id,
        riot_match_id: detail.match_id,
        riot_regional_route: account.regional_route,
        subject_puuid: account.puuid,
        game_started_at: detail.started_at,
        game_ended_at: detail.ended_at
      }

      case Betting.attach_riot_match(match, attrs) do
        {:ok, attached} ->
          handle_result(attached, detail)

        {:error, :duplicate_game} ->
          Betting.system_cancel_match(match)

        {:error, reason} ->
          Logger.warning("Could not attach Riot history to ##{match.id}: #{inspect(reason)}")
      end
    end
  end

  ## Existing live-game tracking

  defp track_due_live_matches do
    Betting.list_due_riot_matches("watching")
    |> Enum.each(fn match ->
      case poll_tracking_targets(match) do
        :live ->
          Betting.record_riot_tracking_success(match)

        :missing ->
          case Betting.record_riot_tracking_miss(match) do
            {:ok, %{riot_tracking_misses: misses} = updated} when misses >= 2 ->
              end_game(updated)

            {:ok, _updated} ->
              :ok

            error ->
              error
          end

        {:error, {:rate_limited, ms}} ->
          defer_match(match, ms)

        {:error, reason} ->
          Logger.warning("Riot spectator tracking failed for ##{match.id}: #{inspect(reason)}")
          Betting.schedule_riot_poll(match, RiotConfig.tracking_poll_seconds())
      end
    end)
  end

  defp poll_tracking_targets(match) do
    targets = tracking_targets(match)

    if targets == [] do
      {:error, :missing_tracking_subject}
    else
      targets
      |> Enum.reduce_while(%{conclusive?: false, error: nil}, fn target, state ->
        case Client.active_game_tracking(target.puuid, target.platform_id) do
          {:ok, %{game_id: game_id}} when game_id == match.riot_game_id ->
            {:halt, :live}

          {:ok, _different} ->
            {:cont, %{state | conclusive?: true}}

          {:error, :not_found} ->
            {:cont, %{state | conclusive?: true}}

          {:error, reason} ->
            {:cont, %{state | error: state.error || reason}}
        end
      end)
      |> case do
        :live -> :live
        %{error: reason} when not is_nil(reason) -> {:error, reason}
        %{conclusive?: true} -> :missing
        _ -> {:error, :inconclusive_tracking_poll}
      end
    end
  end

  defp tracking_targets(match) do
    represented =
      case match.subjects do
        %Ecto.Association.NotLoaded{} ->
          []

        subjects ->
          subjects
          |> Enum.filter(&(is_binary(&1.puuid) and &1.puuid != ""))
          |> Enum.map(&%{puuid: &1.puuid, platform_id: &1.platform_id})
      end

    cond do
      represented != [] ->
        represented

      is_binary(match.subject_puuid) and match.subject_puuid != "" and
        is_binary(match.riot_platform_id) and match.riot_platform_id != "" and
          not is_nil(match.game_started_at) ->
        [%{puuid: match.subject_puuid, platform_id: match.riot_platform_id}]

      true ->
        match.subject_discord_id
        |> Riot.accounts_for_subject()
        |> Enum.map(&%{puuid: &1.puuid, platform_id: &1.platform_id})
    end
  end

  defp end_game(match) do
    case Betting.mark_game_ended(match, DateTime.utc_now()) do
      {:ok, ended} -> settle_match(ended)
      error -> error
    end
  end

  ## Watched-account discovery (lowest priority)

  defp discover_due_accounts(guild_id) do
    index = enabled_account_index()

    Riot.due_watched_accounts()
    |> Enum.each(fn account ->
      case Client.active_game(account.puuid, account.platform_id) do
        {:ok, game} ->
          Riot.record_poll(account, %{
            spectator_status: "live",
            last_live_game_id: game.game_id,
            last_error: nil
          })

          maybe_open_game(guild_id, game, account, index)

        {:error, :not_found} ->
          Riot.record_poll(account, %{
            spectator_status: "idle",
            last_live_game_id: nil,
            last_error: nil
          })

        {:error, {:rate_limited, ms}} ->
          Riot.defer_account(account, ms)

        {:error, reason} ->
          Riot.record_poll(account, %{spectator_status: "error", last_error: inspect(reason)})
      end
    end)
  end

  defp enabled_account_index do
    Riot.list_links()
    |> Enum.filter(& &1.enabled)
    |> Enum.flat_map(fn link -> Enum.map(link.accounts, &{&1.puuid, {&1, link}}) end)
    |> Map.new()
  end

  defp maybe_open_game(guild_id, game, discovering_account, index) do
    linked =
      Enum.flat_map(game.participants, fn participant ->
        case Map.get(index, participant.puuid) do
          nil -> []
          {account, link} -> [{participant, account, link}]
        end
      end)

    teams = linked |> Enum.map(fn {participant, _, _} -> participant.team_id end) |> Enum.uniq()

    cond do
      game.queue_id not in allowed_queues() ->
        :ok

      not is_struct(game.started_at, DateTime) ->
        :ok

      DateTime.compare(DateTime.utc_now(), DateTime.add(game.started_at, 300, :second)) != :lt ->
        :ok

      length(teams) > 1 ->
        Logger.info("Skipping Riot game #{game.game_id}: linked subjects oppose each other")

      linked == [] ->
        :ok

      true ->
        open_discovered_game(guild_id, game, discovering_account, linked)
    end
  end

  defp open_discovered_game(guild_id, game, discovering_account, linked) do
    linked =
      linked
      |> Enum.sort_by(fn {_participant, account, link} -> {link.display_name, account.puuid} end)
      |> Enum.uniq_by(fn {_participant, _account, link} -> link.discord_user_id end)

    [{_participant, subject, primary_link} | _] = linked

    route = subject.regional_route || discovering_account.regional_route
    names = Enum.map(linked, fn {_participant, _account, link} -> link.display_name end)

    subjects =
      Enum.map(linked, fn {participant, account, link} ->
        %{
          discord_user_id: link.discord_user_id,
          puuid: account.puuid,
          display_name: link.display_name,
          platform_id: account.platform_id,
          team_id: participant.team_id,
          champion_id: participant.champion_id
        }
      end)

    attrs = %{
      guild_id: guild_id,
      type: "league",
      title: "Will #{format_names(names)} win?",
      subject_discord_id: primary_link.discord_user_id,
      subject_puuid: subject.puuid,
      subjects: subjects,
      riot_game_id: game.game_id,
      riot_platform_id: game.platform_id,
      riot_regional_route: route,
      riot_match_id: game.match_id,
      game_started_at: game.started_at,
      riot_participants:
        Enum.map(game.participants, fn participant ->
          %{"champion_id" => participant.champion_id, "team_id" => participant.team_id}
        end),
      locks_at: DateTime.add(game.started_at, 300, :second)
    }

    case Betting.open_auto_match(attrs) do
      {:ok, match} ->
        Logger.info("Opened auto Riot market ##{match.id} for #{game.match_id}")

      {:error, :duplicate_game} ->
        :ok

      {:error, reason} ->
        Logger.warning("Could not open Riot market #{game.match_id}: #{inspect(reason)}")
    end
  end

  defp format_names([name]), do: name
  defp format_names([first, second]), do: "#{first} & #{second}"

  defp format_names(names) do
    {last, initial} = List.pop_at(names, -1)
    Enum.join(initial, ", ") <> " & " <> last
  end

  defp reschedule_result_or_abandon(match) do
    anchor = match.game_ended_at || match.inserted_at

    if DateTime.diff(DateTime.utc_now(), anchor, :minute) >=
         EconomyConfig.auto_result_timeout_minutes(),
       do: Betting.mark_abandoned(match),
       else: Betting.schedule_riot_poll(match, RiotConfig.result_poll_seconds())
  end

  defp reschedule_search_or_abandon(match) do
    if DateTime.diff(DateTime.utc_now(), match.inserted_at, :minute) >=
         EconomyConfig.tracked_search_timeout_minutes(),
       do: Betting.mark_abandoned(match),
       else: Betting.schedule_riot_poll(match, RiotConfig.history_poll_seconds())
  end

  defp defer_match(match, milliseconds),
    do: Betting.schedule_riot_poll(match, max(div(milliseconds, 1_000), 1))

  defp allowed_queues,
    do: Application.get_env(:ddbm, :riot_betting_queues, [420, 440, 400, 490, 710])

  defp warn_missing_key_once do
    now = System.system_time(:second)
    previous = :persistent_term.get(@warning_key, 0)

    if now - previous >= 3_600 do
      Logger.warning("Riot integration unavailable: RIOT_API_KEY is not configured")
      :persistent_term.put(@warning_key, now)
    end

    :ok
  end
end
