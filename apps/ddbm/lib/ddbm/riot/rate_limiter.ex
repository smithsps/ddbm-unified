defmodule Ddbm.Riot.RateLimiter do
  use GenServer

  @classes [:settlement, :tracking, :history, :discovery]

  def start_link(opts), do: GenServer.start_link(__MODULE__, opts, name: __MODULE__)

  def acquire(class, now_ms \\ System.monotonic_time(:millisecond)) when class in @classes do
    GenServer.call(__MODULE__, {:acquire, class, now_ms})
  catch
    :exit, _ -> :ok
  end

  def observe(headers, status, now_ms \\ System.monotonic_time(:millisecond)) do
    GenServer.cast(__MODULE__, {:observe, headers, status, now_ms})
  end

  def reset, do: GenServer.call(__MODULE__, :reset)

  @impl true
  def init(opts), do: {:ok, initial(opts)}

  @impl true
  def handle_call(:reset, _from, state), do: {:reply, :ok, initial(state.opts)}

  def handle_call({:acquire, class, now}, _from, state) do
    state = prune(state, now)
    second_limit = state.opts[:per_second] || 18
    window_limit = state.opts[:per_window] || 98
    discovery_limit = state.opts[:discovery_per_window] || 80

    wait =
      cond do
        is_integer(state.paused_until) and now < state.paused_until ->
          state.paused_until - now

        length(state.second) >= second_limit ->
          wait_for(state.second, now, 1_000)

        length(state.window) >= window_limit ->
          wait_for(state.window, now, 120_000)

        class == :discovery and length(state.discovery) >= discovery_limit ->
          wait_for(state.discovery, now, 120_000)

        true ->
          0
      end

    if wait > 0 do
      {:reply, {:defer, wait}, state}
    else
      next = %{
        state
        | second: [now | state.second],
          window: [now | state.window],
          discovery: if(class == :discovery, do: [now | state.discovery], else: state.discovery)
      }

      {:reply, :ok, next}
    end
  end

  @impl true
  def handle_cast({:observe, headers, 429, now}, state) do
    retry_after = header(headers, "retry-after") |> parse_seconds(1)
    paused_until = max(state.paused_until || now, now + retry_after * 1_000)
    {:noreply, %{state | paused_until: paused_until}}
  end

  def handle_cast({:observe, headers, _status, now}, state) do
    counts =
      [header(headers, "x-app-rate-limit-count"), header(headers, "x-method-rate-limit-count")]
      |> Enum.flat_map(&parse_counts/1)
      |> Enum.reduce(%{}, fn {window, count}, acc ->
        Map.update(acc, window, count, &max(&1, count))
      end)

    state =
      state
      |> pad_counter(:second, Map.get(counts, 1), now)
      |> pad_counter(:window, Map.get(counts, 120), now)

    {:noreply, state}
  end

  defp initial(opts) when is_list(opts),
    do: %{opts: opts, second: [], window: [], discovery: [], paused_until: nil}

  defp initial(%{opts: opts}), do: initial(opts)

  defp prune(state, now) do
    %{
      state
      | second: Enum.filter(state.second, &(now - &1 < 1_000)),
        window: Enum.filter(state.window, &(now - &1 < 120_000)),
        discovery: Enum.filter(state.discovery, &(now - &1 < 120_000))
    }
  end

  defp wait_for(values, now, window), do: max(window - (now - Enum.min(values)), 1)

  defp header(headers, wanted) do
    Enum.find_value(headers, fn {key, value} ->
      if String.downcase(to_string(key)) == wanted, do: value
    end)
  end

  defp parse_seconds(value, default) when is_binary(value) do
    case Integer.parse(value) do
      {seconds, _} -> max(seconds, 0)
      :error -> default
    end
  end

  defp parse_seconds([value | _], default), do: parse_seconds(value, default)

  defp parse_seconds(_, default), do: default

  defp parse_counts([value | _]), do: parse_counts(value)

  defp parse_counts(value) when is_binary(value) do
    value
    |> String.split(",")
    |> Enum.flat_map(fn part ->
      case part |> String.trim() |> String.split(":", parts: 2) |> Enum.map(&Integer.parse/1) do
        [{count, ""}, {window, ""}] -> [{window, count}]
        _ -> []
      end
    end)
  end

  defp parse_counts(_), do: []

  defp pad_counter(state, _field, nil, _now), do: state

  defp pad_counter(state, field, count, now) do
    current = Map.fetch!(state, field)
    Map.put(state, field, List.duplicate(now, max(count - length(current), 0)) ++ current)
  end
end
