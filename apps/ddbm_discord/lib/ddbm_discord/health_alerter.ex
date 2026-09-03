defmodule DdbmDiscord.HealthAlerter do
  @moduledoc "Posts deduplicated core-app health alerts to the Discord ops channel."

  use GenServer
  require Logger

  @dedup_seconds 900

  def start_link(_opts), do: GenServer.start_link(__MODULE__, %{}, name: __MODULE__)

  @impl true
  def init(state) do
    Phoenix.PubSub.subscribe(Ddbm.PubSub, "health:alerts")
    {:ok, state}
  end

  @impl true
  def handle_info({:alert, _level, message}, state) do
    now = System.system_time(:second)

    if send_alert?(state, message, now) do
      post(message)
      {:noreply, Map.put(state, message, now)}
    else
      {:noreply, state}
    end
  end

  defp send_alert?(state, message, now) do
    case Map.get(state, message) do
      nil -> true
      sent_at -> now - sent_at >= @dedup_seconds
    end
  end

  defp post(message) do
    channel_id =
      Application.get_env(:ddbm_discord, :ops_channel_id) ||
        Application.get_env(:ddbm_discord, :bot_channel_id)

    if channel_id do
      case DdbmDiscord.DiscordApi.create_message(channel_id, content: message) do
        {:ok, _} -> :ok
        {:error, reason} -> Logger.error("Could not post health alert: #{inspect(reason)}")
      end
    else
      Logger.error("Could not post health alert: no ops or bot channel configured")
    end
  end
end
