defmodule DdbmDiscord.RolePanelTracker do
  @moduledoc """
  Tracks each member's latest ephemeral role panel for the lifetime of its
  interaction token. Opening another panel can then remove the previous one.
  """

  use GenServer

  @token_lifetime :timer.minutes(15)

  def start_link(opts) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @doc "Stores a panel interaction and returns the interaction it replaced."
  def replace(key, interaction) do
    case Process.whereis(__MODULE__) do
      nil -> nil
      _pid -> GenServer.call(__MODULE__, {:replace, key, interaction})
    end
  end

  @impl true
  def init(_opts), do: {:ok, %{}}

  @impl true
  def handle_call({:replace, key, interaction}, _from, panels) do
    previous = Map.get(panels, key)
    if previous, do: Process.cancel_timer(previous.timer)

    generation = make_ref()
    timer = Process.send_after(self(), {:expire, key, generation}, @token_lifetime)
    entry = %{interaction: interaction, generation: generation, timer: timer}

    {:reply, previous && previous.interaction, Map.put(panels, key, entry)}
  end

  @impl true
  def handle_info({:expire, key, generation}, panels) do
    panels =
      case Map.get(panels, key) do
        %{generation: ^generation} -> Map.delete(panels, key)
        _other -> panels
      end

    {:noreply, panels}
  end
end
