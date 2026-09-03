defmodule Ddbm.Health do
  @moduledoc "A small, read-only health snapshot for the bot and HTTP health endpoints."

  use GenServer

  @table :ddbm_health

  def start_link(_opts), do: GenServer.start_link(__MODULE__, %{}, name: __MODULE__)

  @impl true
  def init(state) do
    case :ets.whereis(@table) do
      :undefined -> :ets.new(@table, [:set, :public, :named_table, read_concurrency: true])
      _table -> :ok
    end

    {:ok, state}
  end

  def mark_gateway_event do
    if :ets.whereis(@table) != :undefined do
      :ets.insert(@table, {:gateway_event_at, System.system_time(:second)})
    end

    :ok
  rescue
    ArgumentError -> :ok
  end

  def put(key, value) do
    if :ets.whereis(@table) != :undefined, do: :ets.insert(@table, {key, value})
    :ok
  rescue
    ArgumentError -> :ok
  end

  def get(key, default \\ nil) do
    if :ets.whereis(@table) != :undefined do
      case :ets.lookup(@table, key) do
        [{^key, value}] -> value
        [] -> default
      end
    else
      default
    end
  rescue
    ArgumentError -> default
  end

  def report do
    now = System.system_time(:second)
    verdict = get(:last_verdict, :ok)
    down_since = get(:down_since)
    bad? = verdict not in [:ok, :rate_limited]
    grace = config(:down_grace_seconds, 600)

    status =
      if bad? and is_integer(down_since) and now - down_since >= grace do
        :down
      else
        if bad?, do: :degraded, else: :ok
      end

    %{
      status: status,
      gateway_event_age_s: age(get(:gateway_event_at), now),
      last_check_at: get(:last_check_at),
      detail: detail(verdict, status)
    }
  end

  defp age(timestamp, now) when is_integer(timestamp), do: max(now - timestamp, 0)
  defp age(_, _), do: nil
  defp detail(:ok, _), do: "Discord connectivity is healthy"
  defp detail(:rate_limited, _), do: "Discord is globally rate limited"
  defp detail(verdict, :down), do: "Discord bot is down: #{verdict}"
  defp detail(verdict, :degraded), do: "Discord bot is degraded: #{verdict}"
  defp detail(verdict, _), do: "Discord bot status: #{verdict}"

  defp config(key, default),
    do: Application.get_env(:ddbm, __MODULE__, []) |> Keyword.get(key, default)
end
