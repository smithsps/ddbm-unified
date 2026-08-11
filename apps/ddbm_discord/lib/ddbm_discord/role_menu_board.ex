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
  alias DdbmDiscord.{MessageUpsert, RoleMenuView}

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
  rescue
    error ->
      Logger.error("RoleMenuBoard: menu #{menu_id} render failed: #{Exception.message(error)}")
      {:noreply, state}
  end

  def handle_info(_msg, state), do: {:noreply, state}

  ## Internal

  defp upsert_message(menu) do
    embed = RoleMenuView.embed(menu)
    components = RoleMenuView.components(menu)

    case MessageUpsert.upsert(menu.channel_id, menu.discord_message_id,
           embeds: [embed],
           components: components
         ) do
      {:created, message} ->
        RoleMenus.set_message_id(menu, to_string(message.id))

      {:updated, _message} ->
        :ok

      {:error, error} ->
        action = if menu.discord_message_id, do: "edit", else: "post"
        Logger.error("RoleMenuBoard: failed to #{action} menu #{menu.id}: #{inspect(error)}")
    end
  end
end
