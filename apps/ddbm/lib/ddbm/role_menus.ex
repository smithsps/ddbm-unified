defmodule Ddbm.RoleMenus do
  @moduledoc """
  Self-service Discord role menus: an admin builds a menu (title + a list of
  role options) in the web UI, and the bot posts it as a message with one
  launcher button. Clicking it opens a private, edit-in-place role panel for
  that member.

  Like `Ddbm.Betting`, this context is the single source of truth: after every
  committed write it broadcasts `{:menu_changed, menu_id}` over `Ddbm.PubSub`.
  The bot-side `DdbmDiscord.RoleMenuBoard` subscribes and owns the actual
  Discord message (create on first change, edit thereafter).

  Discord ids (`guild_id`, `channel_id`, `role_id`, `discord_message_id`) are
  stored as strings; convert Nostrum integers with `to_string/1` at the
  boundary.
  """

  import Ecto.Query, warn: false

  alias Ddbm.Repo
  alias Ddbm.RoleMenus.{Menu, Option}

  @pubsub Ddbm.PubSub
  @topic "role_menus"

  ## PubSub

  @doc """
  Subscribes the calling process to role-menu change notifications. Messages
  are `{:menu_changed, menu_id}`. The bot's `RoleMenuBoard` subscribes so it
  can (re)post/edit the Discord message whenever the menu changes.
  """
  def subscribe do
    Phoenix.PubSub.subscribe(@pubsub, @topic)
  end

  # Best-effort broadcast after a successful, committed change.
  defp broadcast(menu_id) do
    Phoenix.PubSub.broadcast(@pubsub, @topic, {:menu_changed, menu_id})
    :ok
  end

  ## Queries

  @doc "Lists all menus (options preloaded, ordered by position), newest first."
  def list_menus do
    Menu
    |> order_by([m], desc: m.inserted_at)
    |> Repo.all()
    |> Repo.preload(options: option_order())
  end

  @doc "Gets a menu by id with its options (ordered by position), raising if missing."
  def get_menu!(id) do
    Menu
    |> Repo.get!(id)
    |> Repo.preload(options: option_order())
  end

  @doc "Gets a menu by id with its options, or nil."
  def get_menu(id) do
    case Repo.get(Menu, id) do
      nil -> nil
      menu -> Repo.preload(menu, options: option_order())
    end
  end

  @doc "Gets a menu's option for the given `role_id`, or nil."
  def get_option_by_role(menu_id, role_id) do
    Repo.get_by(Option, menu_id: menu_id, role_id: to_string(role_id))
  end

  @doc "Lists Discord roles available to the role-menu admin UI."
  def list_available_roles(guild_id) do
    provider =
      Application.get_env(
        :ddbm,
        :role_menu_role_provider,
        Ddbm.RoleMenus.NoopRoleProvider
      )

    provider.list_roles(guild_id)
  end

  @doc "Gets the menu (options preloaded) whose posted message is `discord_message_id`, or nil."
  def get_menu_by_message_id(discord_message_id) do
    case Repo.get_by(Menu, discord_message_id: to_string(discord_message_id)) do
      nil -> nil
      menu -> Repo.preload(menu, options: option_order())
    end
  end

  defp option_order, do: from(o in Option, order_by: [asc: o.position, asc: o.id])

  ## Menu writes

  @doc """
  Creates a menu. Accepts an atom- or string-keyed map with `guild_id`,
  `channel_id`, `title`, and optional `description`.
  """
  def create_menu(attrs) do
    %Menu{}
    |> Menu.changeset(attrs)
    |> Repo.insert()
    |> tap_ok(fn menu -> broadcast(menu.id) end)
  end

  @doc "Updates a menu's title/description/channel."
  def update_menu(%Menu{} = menu, attrs) do
    menu
    |> Menu.changeset(attrs)
    |> Repo.update()
    |> tap_ok(fn m -> broadcast(m.id) end)
  end

  @doc "Deletes a menu and (cascade) its options."
  def delete_menu(%Menu{} = menu), do: Repo.delete(menu)

  @doc """
  Asks the bot's `RoleMenuBoard` to (re)post or edit this menu's Discord
  message by broadcasting a change. The board owns the actual Discord call.
  """
  def post_menu(%Menu{} = menu) do
    broadcast(menu.id)
    {:ok, menu}
  end

  @doc """
  Stores the posted Discord message id on a menu. Only broadcasts when the id
  actually changes, so the board storing an id it just posted doesn't loop.
  """
  def set_message_id(%Menu{} = menu, message_id) do
    message_id = message_id && to_string(message_id)

    if menu.discord_message_id == message_id do
      {:ok, menu}
    else
      menu
      |> Menu.message_changeset(%{discord_message_id: message_id})
      |> Repo.update()
      |> tap_ok(fn m -> broadcast(m.id) end)
    end
  end

  ## Option writes

  @doc """
  Adds an option (a role button) to a menu. `attrs` needs `role_id` and
  `label`, with optional `emoji` and `position`; `position` defaults to the
  next slot. `menu_id`/`role_id` are set programmatically.
  """
  def add_option(%Menu{} = menu, attrs) do
    attrs = normalize_keys(attrs)
    position = attrs[:position] || next_position(menu.id)

    %Option{menu_id: menu.id, role_id: to_string(attrs[:role_id])}
    |> Option.changeset(%{
      label: attrs[:label],
      emoji: presence(attrs[:emoji]),
      position: position
    })
    |> Repo.insert()
    |> tap_ok(fn _ -> broadcast(menu.id) end)
  end

  @doc "Deletes an option."
  def delete_option(%Option{} = option) do
    option
    |> Repo.delete()
    |> tap_ok(fn o -> broadcast(o.menu_id) end)
  end

  defp next_position(menu_id) do
    Option
    |> where([o], o.menu_id == ^menu_id)
    |> select([o], max(o.position))
    |> Repo.one()
    |> case do
      nil -> 0
      max -> max + 1
    end
  end

  ## Internal

  defp normalize_keys(attrs) do
    Map.new(attrs, fn
      {k, v} when is_atom(k) -> {k, v}
      {k, v} when is_binary(k) -> {String.to_existing_atom(k), v}
    end)
  end

  defp presence(nil), do: nil

  defp presence(value) when is_binary(value) do
    case String.trim(value) do
      "" -> nil
      trimmed -> trimmed
    end
  end

  # Runs `fun` for its side effects on the `{:ok, value}` path, returning the
  # original result unchanged.
  defp tap_ok({:ok, value} = result, fun) do
    fun.(value)
    result
  end

  defp tap_ok(other, _fun), do: other
end
