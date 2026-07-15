defmodule DdbmDiscord.RoleMenuBoard do
  @moduledoc """
  Single GenServer that owns the Discord message for every role menu. It
  subscribes to `Ddbm.RoleMenus` change notifications and, processing its
  mailbox sequentially, serializes all message create/edit calls so concurrent
  changes can't clobber each other.

  On each `{:menu_changed, id}` it reloads the menu: if no `discord_message_id`
  is stored yet it posts the message (embed + buttons) into the menu's
  `channel_id` and stores the id, otherwise it edits the existing message. This
  is a near-copy of `DdbmDiscord.MatchBoard`; the channel comes from the menu
  row rather than app config.
  """

  use GenServer
  require Logger

  alias Ddbm.RoleMenus
  alias DdbmDiscord.DiscordApi
  alias DdbmDiscord.RoleMenuView

  def start_link(opts) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    RoleMenus.subscribe()

    # Refresh persisted messages after every bot restart. This both repairs any
    # edits missed while the bot was offline and rolls out view changes without
    # requiring an admin to touch each menu.
    Enum.each(RoleMenus.list_menus(), fn menu ->
      send(self(), {:menu_changed, menu.id})
    end)

    {:ok, %{}}
  end

  @impl true
  def handle_info({:menu_changed, menu_id}, state) do
    case RoleMenus.get_menu(menu_id) do
      nil -> :ok
      menu -> upsert_message(menu)
    end

    {:noreply, state}
  end

  def handle_info(_msg, state), do: {:noreply, state}

  ## Internal

  defp upsert_message(menu) do
    embed = RoleMenuView.embed(menu)
    components = RoleMenuView.components(menu)
    # Discord ids are stored as strings, but Nostrum's REST API expects integer
    # snowflakes for the channel (and message) id.
    channel_id = String.to_integer(menu.channel_id)

    case menu.discord_message_id do
      nil ->
        case DiscordApi.create_message(channel_id, embeds: [embed], components: components) do
          {:ok, message} ->
            RoleMenus.set_message_id(menu, to_string(message.id))

          {:error, error} ->
            Logger.error("RoleMenuBoard: failed to post menu #{menu.id}: #{inspect(error)}")
        end

      message_id ->
        case DiscordApi.edit_message(channel_id, String.to_integer(message_id),
               embeds: [embed],
               components: components
             ) do
          {:ok, _} ->
            :ok

          {:error, error} ->
            Logger.error("RoleMenuBoard: failed to edit menu #{menu.id}: #{inspect(error)}")
        end
    end
  end
end
