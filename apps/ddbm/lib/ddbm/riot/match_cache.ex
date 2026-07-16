defmodule Ddbm.Riot.MatchCache do
  use GenServer

  def start_link(_opts), do: GenServer.start_link(__MODULE__, %{}, name: __MODULE__)
  def get(key), do: GenServer.call(__MODULE__, {:get, key})
  def put(key, value, ttl_ms), do: GenServer.cast(__MODULE__, {:put, key, value, ttl_ms})
  def clear, do: GenServer.call(__MODULE__, :clear)

  @impl true
  def init(state), do: {:ok, state}

  @impl true
  def handle_call({:get, key}, _from, state) do
    now = System.monotonic_time(:millisecond)

    case Map.get(state, key) do
      {value, expires} when expires > now -> {:reply, {:ok, value}, state}
      nil -> {:reply, :miss, state}
      _ -> {:reply, :miss, Map.delete(state, key)}
    end
  end

  def handle_call(:clear, _from, _state), do: {:reply, :ok, %{}}

  @impl true
  def handle_cast({:put, key, value, ttl}, state) do
    {:noreply, Map.put(state, key, {value, System.monotonic_time(:millisecond) + ttl})}
  end
end
