defmodule Ddbm.Workers.GatewayHealthCheckWorker do
  @moduledoc """
  Watches the Nostrum gateway connection and force-reconnects a shard that
  looks stuck.

  Nostrum's own heartbeat-ACK watchdog only fires once a shard reaches the
  `:connected` state; if the underlying `gen_statem` wedges earlier (e.g. a
  half-open TCP/TLS connect that never errors and never completes), nothing
  in its supervision tree ever notices and the shard sits dead forever with
  no crash and no log line.
  """

  use Oban.Worker, queue: :discord, max_attempts: 1
  require Logger

  # Nostrum modules are available at runtime via the ddbm_discord dependency.
  @compile {:no_warn_undefined, [Nostrum.Util, Nostrum.Shard.Supervisor]}

  @unhealthy_threshold 3
  @reconnect_cooldown_seconds 300
  @probe_timeout_ms 10_000

  @impl Oban.Worker
  def perform(%Oban.Job{}) do
    if Process.whereis(Nostrum.Shard.Supervisor), do: check_shards()
    :ok
  end

  defp check_shards do
    case bounded_latencies() do
      :timeout ->
        Logger.error(
          "Gateway health check: latency probe timed out — shard(s) appear fully wedged"
        )

        Enum.each(registered_shard_nums(), &kill_shard_session/1)

      {:ok, latencies} ->
        Enum.each(latencies, fn {shard_num, latency} -> evaluate(shard_num, latency) end)
    end
  end

  defp bounded_latencies do
    task = Task.async(fn -> Nostrum.Util.get_all_shard_latencies() end)

    case Task.yield(task, @probe_timeout_ms) || Task.shutdown(task, :brutal_kill) do
      {:ok, latencies} -> {:ok, latencies}
      _ -> :timeout
    end
  end

  # Each shard's top-level supervisor registers itself as `Nostrum.Shard-N`
  # (see Nostrum.Shard.start_link), so shard numbers can be recovered from
  # the process registry alone — no message has to reach a possibly-wedged
  # process, which matters here since this path only runs after the bounded
  # latency probe (which itself talks to the shard) has already timed out.
  defp registered_shard_nums do
    Process.registered()
    |> Enum.flat_map(fn name ->
      case Atom.to_string(name) do
        "Nostrum.Shard-" <> num -> [String.to_integer(num)]
        _ -> []
      end
    end)
  end

  defp evaluate(shard_num, latency) when is_integer(latency) do
    if unhealthy_count(shard_num) > 0 do
      Logger.info("Gateway health check: shard #{shard_num} recovered (latency #{latency}ms)")
    end

    reset_shard(shard_num)
  end

  defp evaluate(shard_num, nil) do
    count = bump_unhealthy_count(shard_num)

    case action_for(count, cooldown_elapsed?(shard_num)) do
      :noop ->
        :ok

      :reconnect ->
        Logger.warning(
          "Gateway health check: shard #{shard_num} unhealthy for #{count} consecutive checks, forcing reconnect"
        )

        force_reconnect(shard_num)
        stamp_action(shard_num)
        reset_shard(shard_num)
    end
  end

  @doc false
  # Pure decision extracted for testability: given how many consecutive
  # checks a shard has been unhealthy for, and whether the reconnect cooldown
  # has elapsed, decide whether to act.
  def action_for(count, _cooldown_elapsed?) when count < @unhealthy_threshold, do: :noop
  def action_for(_count, false), do: :noop
  def action_for(_count, true), do: :reconnect

  defp force_reconnect(shard_num) do
    resume = Nostrum.Shard.Supervisor.disconnect(shard_num)
    Nostrum.Shard.Supervisor.reconnect(resume)
  catch
    :exit, reason ->
      Logger.error(
        "Gateway health check: graceful reconnect failed for shard #{shard_num} (#{inspect(reason)}); killing session"
      )

      kill_shard_session(shard_num)
  end

  defp kill_shard_session(shard_num) do
    :"Nostrum.Shard-#{shard_num}"
    |> Supervisor.which_children()
    |> Enum.find(fn {id, _pid, _type, _modules} -> id == Nostrum.Shard.Session end)
    |> case do
      {_id, pid, _type, _modules} when is_pid(pid) ->
        Logger.error("Gateway health check: force-killing wedged shard #{shard_num} session")
        Process.exit(pid, :kill)

      _ ->
        :ok
    end
  rescue
    _ -> :ok
  catch
    :exit, _ -> :ok
  end

  ## Per-shard state (:persistent_term — small, low-churn, matches
  ## RiotBettingWorker's warning-throttle key)

  defp unhealthy_count(shard_num), do: :persistent_term.get(count_key(shard_num), 0)

  defp bump_unhealthy_count(shard_num) do
    count = unhealthy_count(shard_num) + 1
    :persistent_term.put(count_key(shard_num), count)
    count
  end

  defp reset_shard(shard_num) do
    :persistent_term.put(count_key(shard_num), 0)
  end

  defp cooldown_elapsed?(shard_num) do
    case :persistent_term.get(action_key(shard_num), nil) do
      nil -> true
      last -> System.system_time(:second) - last >= @reconnect_cooldown_seconds
    end
  end

  defp stamp_action(shard_num) do
    :persistent_term.put(action_key(shard_num), System.system_time(:second))
  end

  defp count_key(shard_num), do: {__MODULE__, :unhealthy_count, shard_num}
  defp action_key(shard_num), do: {__MODULE__, :last_action_at, shard_num}
end
