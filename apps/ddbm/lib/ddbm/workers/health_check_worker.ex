defmodule Ddbm.Workers.HealthCheckWorker do
  @moduledoc "Checks Discord gateway and REST reachability, then applies a bounded repair ladder."

  use Oban.Worker,
    queue: :discord,
    max_attempts: 1,
    unique: [period: 90, states: [:available, :scheduled, :executing]]

  require Logger

  @compile {:no_warn_undefined,
            [
              Nostrum.Util,
              Nostrum.Shard.Supervisor,
              Nostrum.Api.Self,
              Nostrum.Api.Ratelimiter,
              Nostrum.Supervisor
            ]}
  @impl Oban.Worker
  def timeout(_job), do: :timer.seconds(45)

  @impl Oban.Worker
  def perform(%Oban.Job{}) do
    if config(:enabled, true) do
      if Process.whereis(Nostrum.Shard.Supervisor) || Process.whereis(Nostrum.Supervisor) do
        now = System.system_time(:second)
        verdict = combined_verdict(gateway_verdict(), rest_verdict(rest_signals()))
        Ddbm.Health.put(:last_check_at, now)
        Ddbm.Health.put(:last_verdict, verdict)
        update_down_since(verdict, now)
        handle_verdict(verdict, now)
      end
    end

    :ok
  end

  @doc false
  def gateway_verdict_for(:timeout, _shard_children_empty?), do: :gateway_wedged
  def gateway_verdict_for({:ok, latencies}, true) when is_map(latencies), do: :gateway_wedged

  def gateway_verdict_for({:ok, latencies}, _shard_children_empty?) when map_size(latencies) == 0,
    do: :gateway_wedged

  def gateway_verdict_for({:ok, latencies}, _shard_children_empty?) when is_map(latencies) do
    if Enum.all?(latencies, fn {_shard, latency} -> is_integer(latency) end) do
      :ok
    else
      :gateway_wedged
    end
  end

  @doc false
  def rest_verdict(%{self_get: :ok}), do: :ok
  def rest_verdict(%{ratelimiter_state: :global_limit}), do: :rate_limited
  def rest_verdict(%{ratelimiter_state: {:global_limit, _}}), do: :rate_limited
  def rest_verdict(%{discord_reachable?: false}), do: :discord_down
  def rest_verdict(_signals), do: :wedged

  @doc false
  def repair_action(verdict, streak, repair_fired?, cooldown_elapsed?, long_cooldown_elapsed?) do
    cond do
      verdict in [:ok, :discord_down, :rate_limited] ->
        :noop

      streak >= config(:rung_2_streak, 6) and repair_fired? and long_cooldown_elapsed? ->
        :stop_app

      streak >= config(:rung_1_streak, 3) and cooldown_elapsed? and verdict == :gateway_wedged ->
        :repair_gateway

      streak >= config(:rung_1_streak, 3) and cooldown_elapsed? and verdict == :wedged ->
        :restart_ratelimiter

      true ->
        :noop
    end
  end

  defp gateway_verdict do
    if Process.whereis(Nostrum.Shard.Supervisor) do
      children_empty? = shard_children_empty?()
      probe = if children_empty?, do: {:ok, %{}}, else: bounded_latencies()
      verdict = gateway_verdict_for(probe, children_empty?)

      if children_empty? do
        Logger.error("Gateway health check: shard supervisor has no children")
      else
        case probe do
          :timeout ->
            Logger.error("Gateway health check: latency probe timed out")

          {:ok, latencies} when map_size(latencies) == 0 ->
            Logger.error("Gateway health check: no gateway shards reported")

          {:ok, _latencies} ->
            :ok
        end
      end

      verdict
    else
      :ok
    end
  end

  defp bounded_latencies do
    case bounded(fn -> Nostrum.Util.get_all_shard_latencies() end) do
      {:ok, latencies} -> {:ok, latencies}
      _ -> :timeout
    end
  end

  defp shard_children_empty? do
    DynamicSupervisor.which_children(Nostrum.Shard.Supervisor) == []
  rescue
    _ -> false
  catch
    :exit, _ -> false
  end

  defp rest_signals do
    %{
      self_get: self_get(),
      ratelimiter_state: ratelimiter_state(),
      discord_reachable?: discord_reachable?()
    }
  end

  defp self_get do
    case bounded(fn -> Nostrum.Api.Self.get() end) do
      {:ok, {:ok, _}} -> :ok
      {:ok, :ok} -> :ok
      {:ok, result} -> {:error, result}
      error -> {:error, error}
    end
  end

  defp ratelimiter_state do
    case bounded(fn -> :sys.get_state(Nostrum.Api.Ratelimiter, 2_000) end) do
      {:ok, {state, _data}} -> state
      {:ok, state} when is_atom(state) or is_tuple(state) -> state
      _ -> :unknown
    end
  end

  defp discord_reachable? do
    case Req.get("https://discord.com/api/v10/gateway",
           retry: false,
           connect_options: [timeout: 3_000],
           receive_timeout: 4_000
         ) do
      {:ok, %{status: status}} when status in 200..299 -> true
      {:ok, %{status: 401}} -> true
      _ -> false
    end
  rescue
    _ -> false
  end

  defp bounded(fun) do
    task = Task.Supervisor.async_nolink(Ddbm.Health.TaskSupervisor, fun)

    case Task.yield(task, probe_timeout()) || Task.shutdown(task, :brutal_kill) do
      {:ok, result} -> {:ok, result}
      {:exit, reason} -> {:error, reason}
      nil -> :timeout
    end
  end

  defp combined_verdict(:gateway_wedged, _), do: :gateway_wedged
  defp combined_verdict(_, :ok), do: :ok
  defp combined_verdict(_, verdict), do: verdict

  defp force_reconnect(shard_num) do
    case bounded(fn -> Nostrum.Shard.Supervisor.disconnect(shard_num) end) do
      {:ok, resume} ->
        case bounded(fn -> Nostrum.Shard.Supervisor.reconnect(resume) end) do
          {:ok, _} -> :ok
          _ -> kill_shard_session(shard_num)
        end

      _ ->
        kill_shard_session(shard_num)
    end
  rescue
    _ -> kill_shard_session(shard_num)
  catch
    :exit, _ -> kill_shard_session(shard_num)
  end

  defp registered_shard_nums do
    Process.registered()
    |> Enum.flat_map(fn name ->
      case Atom.to_string(name) do
        "Nostrum.Shard-" <> num -> [String.to_integer(num)]
        _ -> []
      end
    end)
  end

  defp kill_shard_session(shard_num) do
    :"Nostrum.Shard-#{shard_num}"
    |> Supervisor.which_children()
    |> Enum.find(fn {id, _pid, _type, _modules} -> id == Nostrum.Shard.Session end)
    |> case do
      {_id, pid, _type, _modules} when is_pid(pid) -> Process.exit(pid, :kill)
      _ -> :ok
    end
  rescue
    _ -> :ok
  catch
    :exit, _ -> :ok
  end

  defp handle_verdict(:ok, _now) do
    if :persistent_term.get(repair_fired_key(), false),
      do: alert(:info, "DDBM Discord health recovered")

    :persistent_term.put(rest_streak_key(), 0)
    :persistent_term.put(repair_fired_key(), false)
    :persistent_term.put(discord_down_alerted_key(), false)
    Ddbm.Health.put(:down_since, nil)
  end

  defp handle_verdict(verdict, now) do
    if verdict == :discord_down and not :persistent_term.get(discord_down_alerted_key(), false) do
      critical(verdict, :alert, "Discord appears unreachable")
      :persistent_term.put(discord_down_alerted_key(), true)
    end

    if verdict != :discord_down, do: :persistent_term.put(discord_down_alerted_key(), false)
    if verdict == :rate_limited, do: Logger.info("Discord health check: globally rate limited")
    streak = :persistent_term.get(rest_streak_key(), 0) + 1
    :persistent_term.put(rest_streak_key(), streak)
    fired? = :persistent_term.get(repair_fired_key(), false)
    last = :persistent_term.get(intervention_key(), nil)

    action =
      repair_action(
        verdict,
        streak,
        fired?,
        elapsed?(last, now, config(:rung_1_cooldown_seconds, 300)),
        elapsed?(last, now, config(:rung_2_cooldown_seconds, 1_800))
      )

    run_action(action, verdict, now)
  end

  defp run_action(:noop, _verdict, _now), do: :ok

  defp run_action(action, verdict, _now)
       when action in [:repair_gateway, :restart_ratelimiter, :stop_app] do
    case config(:auto_repair, :on) do
      :off -> :ok
      :log_only -> log_action(verdict, action)
      :on -> run_repair(action, verdict, System.system_time(:second))
    end
  end

  defp run_repair(:repair_gateway, verdict, now) do
    log_action(verdict, :repair_gateway)

    case registered_shard_nums() do
      [shard | _] -> force_reconnect(shard)
      [] -> :ok
    end

    stamp_intervention(now)
  end

  defp run_repair(:restart_ratelimiter, verdict, now) do
    log_action(verdict, :restart_ratelimiter)
    restart_ratelimiter()
    stamp_intervention(now)
  end

  defp run_repair(:stop_app, verdict, now) do
    log_action(verdict, :stop_app)
    alert(:critical, "DDBM Discord health repair failed; stopping app for container restart")
    stamp_intervention(now)
    System.stop(0)
  end

  defp restart_ratelimiter do
    if Process.whereis(Nostrum.Supervisor) do
      try do
        :ok = Supervisor.terminate_child(Nostrum.Supervisor, Nostrum.Api.Ratelimiter)

        case Supervisor.restart_child(Nostrum.Supervisor, Nostrum.Api.Ratelimiter) do
          :ok ->
            :ok

          {:ok, _pid} ->
            :ok

          {:error, reason} ->
            Logger.error("Could not restart Discord ratelimiter: #{inspect(reason)}")
        end
      rescue
        error ->
          Logger.error("Could not restart Discord ratelimiter: #{Exception.message(error)}")
      catch
        :exit, reason -> Logger.error("Could not restart Discord ratelimiter: #{inspect(reason)}")
      end
    end
  end

  defp log_action(verdict, action),
    do: critical(verdict, action, "Discord health check intervention: #{action}")

  defp critical(verdict, action, message) do
    Logger.critical(message, health_check: true, verdict: verdict, action: action)
    alert(:critical, message)
  end

  defp alert(level, message),
    do: Phoenix.PubSub.broadcast(Ddbm.PubSub, "health:alerts", {:alert, level, message})

  defp update_down_since(verdict, _now) when verdict in [:ok, :rate_limited],
    do: Ddbm.Health.put(:down_since, nil)

  defp update_down_since(_verdict, now),
    do: Ddbm.Health.put(:down_since, Ddbm.Health.get(:down_since, now))

  defp elapsed?(nil, _now, _cooldown), do: true
  defp elapsed?(last, now, cooldown), do: now - last >= cooldown

  defp stamp_intervention(now),
    do:
      (
        :persistent_term.put(intervention_key(), now)
        :persistent_term.put(repair_fired_key(), true)
        Ddbm.Health.put(:last_intervention_at, now)
      )

  defp rest_streak_key, do: {__MODULE__, :rest_failure_streak}
  defp repair_fired_key, do: {__MODULE__, :repair_fired}
  defp intervention_key, do: {__MODULE__, :last_intervention_at}
  defp discord_down_alerted_key, do: {__MODULE__, :discord_down_alerted}

  defp probe_timeout, do: config(:probe_timeout_ms, 10_000)

  defp config(key, default),
    do: Application.get_env(:ddbm, __MODULE__, []) |> Keyword.get(key, default)
end
