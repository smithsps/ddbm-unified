defmodule DdbmDiscord.RoleMenuInteractions do
  @moduledoc """
  Handles role-menu component interactions (type 3).

  Two custom-id shapes, both routed here by the `"rr:"` prefix:

    * `"rr:open:" <> menu_id` — the "Manage my roles" button on the shared
      channel message. Opens an **ephemeral panel** (response type 4, ephemeral)
      with a toggle button per role, styled from the clicker's current roles.
    * `"rr:tog:" <> menu_id <> ":" <> role_id` — a toggle button inside the
      panel. Adds/removes the role and edits the panel **in place** (response
      type 7, `UPDATE_MESSAGE`) so the user sees live state with no new messages.

  Source of truth for "does the user have this role?" during toggles is the
  **panel's own button styles** (`interaction.message.components`), not
  `interaction.member.roles`. The member payload can lag a just-applied change
  and make rapid toggles flicker; the panel the user is looking at can't. We
  read `member.roles` only once, when the panel is first opened.
  """

  require Logger
  alias Ddbm.RoleMenus
  alias DdbmDiscord.DiscordApi
  alias DdbmDiscord.RolePanelTracker
  alias DdbmDiscord.RoleMenuView
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  # Interaction response types.
  @channel_message 4
  @update_message 7
  @ephemeral_flag 64

  @doc "Handles a role-menu button click."
  def handle_button(%{data: %{custom_id: "rr:open:" <> menu_id}} = interaction) do
    open_panel(interaction, menu_id)
  end

  def handle_button(%{data: %{custom_id: "rr:tog:" <> rest}} = interaction) do
    toggle(interaction, rest)
  end

  def handle_button(interaction) do
    Helper.reply_ephemeral(interaction, "That button isn't active anymore.")
  end

  ## Open panel

  defp open_panel(interaction, menu_id) do
    case load_menu(menu_id) do
      nil ->
        Helper.reply_ephemeral(interaction, "This role menu is no longer available.")

      menu ->
        held = member_role_ids(interaction)

        result =
          respond(interaction, @channel_message, %{
            flags: @ephemeral_flag,
            content: panel_header(menu),
            components: RoleMenuView.panel_components(menu, held)
          })

        if successful?(result), do: replace_open_panel(interaction)
        result
    end
  end

  ## Toggle

  defp toggle(interaction, rest) do
    case split_toggle(rest) do
      [menu_id, role_id] ->
        case load_menu(menu_id) do
          nil ->
            update_unavailable_panel(interaction, "This role menu is no longer available.")

          menu ->
            case Enum.find(menu.options, &(&1.role_id == role_id)) do
              nil ->
                update_panel(
                  interaction,
                  menu,
                  held_from_panel(interaction),
                  "That role is no longer available."
                )

              option ->
                apply_toggle(interaction, menu, option)
            end
        end

      nil ->
        update_unavailable_panel(interaction, "That button isn't active anymore.")
    end
  end

  defp apply_toggle(interaction, menu, option) do
    with {:ok, guild_id, user_id} <- member_target(interaction) do
      role_id = option.role_id
      held = held_from_panel(interaction)
      had? = MapSet.member?(held, role_id)

      result =
        if had? do
          DiscordApi.remove_member_role(guild_id, user_id, role_id)
        else
          DiscordApi.add_member_role(guild_id, user_id, role_id)
        end

      {new_held, error_message} =
        case result do
          {:ok} ->
            {flip(held, role_id, had?), nil}

          {:ok, _} ->
            {flip(held, role_id, had?), nil}

          {:error, error} ->
            log_failure(had?, error)
            {held, "I couldn't update that role. Please try again."}
        end

      update_panel(interaction, menu, new_held, error_message)
    else
      :error ->
        update_panel(
          interaction,
          menu,
          held_from_panel(interaction),
          "Role buttons can only be used inside the server."
        )
    end
  end

  defp flip(held, role_id, true), do: MapSet.delete(held, role_id)
  defp flip(held, role_id, false), do: MapSet.put(held, role_id)

  defp log_failure(had?, error) do
    action = if had?, do: "remove", else: "add"
    Logger.error("RoleMenuInteractions: #{action} role failed: #{inspect(error)}")
  end

  ## Internal

  # The clicker's current roles as reported by the interaction member (used only
  # at panel open). Nostrum hands role ids as integers; normalise to strings.
  defp member_role_ids(interaction) do
    case Map.get(interaction, :member) do
      %{roles: roles} when is_list(roles) -> Enum.map(roles, &to_string/1)
      _ -> []
    end
  end

  defp member_target(%{guild_id: guild_id, member: %{user_id: user_id}})
       when not is_nil(guild_id) and not is_nil(user_id),
       do: {:ok, guild_id, user_id}

  defp member_target(_interaction), do: :error

  # The set of role ids the panel currently shows as held, read from the toggle
  # buttons' styles — self-consistent regardless of gateway propagation lag.
  defp held_from_panel(interaction) do
    interaction
    |> panel_buttons()
    |> Enum.filter(&held_button?/1)
    |> Enum.map(&role_id_from_button/1)
    |> Enum.reject(&is_nil/1)
    |> MapSet.new()
  end

  defp panel_buttons(interaction) do
    case Map.get(interaction, :message) do
      %{components: rows} when is_list(rows) ->
        Enum.flat_map(rows, fn row -> Map.get(row, :components) || [] end)

      _ ->
        []
    end
  end

  defp held_button?(%{custom_id: "rr:tog:" <> _, style: style}),
    do: style == RoleMenuView.held_style()

  defp held_button?(_), do: false

  defp role_id_from_button(%{custom_id: custom_id}) when is_binary(custom_id) do
    custom_id |> String.split(":") |> List.last()
  end

  defp role_id_from_button(_), do: nil

  defp split_toggle(rest) do
    case String.split(rest, ":", parts: 2) do
      [menu_id, role_id] when menu_id != "" and role_id != "" -> [menu_id, role_id]
      _ -> nil
    end
  end

  defp load_menu(menu_id) do
    case Integer.parse(menu_id) do
      {id, ""} -> RoleMenus.get_menu(id)
      _ -> nil
    end
  end

  defp panel_header(menu), do: "**#{menu.title}** — tap to toggle a role on or off:"

  defp replace_open_panel(interaction) do
    with {:ok, guild_id, user_id} <- member_target(interaction),
         previous when not is_nil(previous) <-
           RolePanelTracker.replace({guild_id, user_id}, interaction) do
      case DiscordApi.delete_interaction_response(previous) do
        {:error, error} ->
          Logger.debug("RoleMenuInteractions: previous panel cleanup failed: #{inspect(error)}")

        _success ->
          :ok
      end
    else
      _ -> :ok
    end
  end

  defp successful?({:ok}), do: true
  defp successful?({:ok, _value}), do: true
  defp successful?(_result), do: false

  defp update_panel(interaction, menu, held, error_message) do
    content =
      case error_message do
        nil -> panel_header(menu)
        message -> panel_header(menu) <> "\n\n⚠️ " <> message
      end

    respond(interaction, @update_message, %{
      content: content,
      components: RoleMenuView.panel_components(menu, MapSet.to_list(held))
    })
  end

  defp update_unavailable_panel(interaction, message) do
    respond(interaction, @update_message, %{
      content: "⚠️ " <> message,
      components: []
    })
  end

  defp respond(interaction, type, data) do
    DiscordApi.create_interaction_response(interaction, %{type: type, data: data})
  end
end
