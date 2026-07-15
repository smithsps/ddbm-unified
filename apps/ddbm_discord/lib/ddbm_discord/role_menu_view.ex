defmodule DdbmDiscord.RoleMenuView do
  @moduledoc """
  Builds the two Discord surfaces for a `Ddbm.RoleMenus.Menu`:

    * The **shared channel message** (`embed/1` + `components/1`): an embed listing
      the roles and a single "Manage my roles" launcher button.
    * The **private per-user panel** (`panel_components/2`): a button per role,
      styled ✅/green when the clicker holds it and ▫️/grey when they don't. The
      panel is opened ephemerally and edited in place as the user toggles, so it
      always shows that user's own live state (which a shared message can't).

  Custom ids drive routing (`DdbmDiscord.RoleMenuInteractions`):

    * `"rr:open:" <> menu_id`            — launcher on the shared message
    * `"rr:tog:" <> menu_id <> ":" <> role_id` — a toggle button in the panel

  Role identity lives in the id; the clicker's identity always comes from the
  interaction. Discord caps buttons at 5 per row / 25 per message, so panel
  buttons are chunked into rows of 5 (any beyond 25 are dropped).
  """

  alias Ddbm.RoleMenus.Menu
  alias Nostrum.Struct.Component.{ActionRow, Button}
  alias Nostrum.Constants.ButtonStyle

  @blurple 0x5865F2
  @max_buttons 25
  @row_size 5
  @held_mark "✅"
  @unheld_mark "▫️"

  @doc "The style Discord reports for a button the user currently holds."
  def held_style, do: ButtonStyle.success()

  @doc "Builds the embed map for the shared channel message."
  def embed(%Menu{} = menu) do
    %{
      title: menu.title,
      description: description(menu),
      color: @blurple
    }
  end

  @doc "Builds the shared message's components: a single 'Manage my roles' button."
  def components(%Menu{} = menu) do
    [
      ActionRow.action_row([
        Button.interaction_button("⚙️ Manage my roles", "rr:open:#{menu.id}",
          style: ButtonStyle.primary()
        )
      ])
    ]
  end

  @doc """
  Builds the private panel's components: a toggle button per role, styled by
  whether `held_role_ids` (a list/MapSet of role id strings) contains it.
  """
  def panel_components(%Menu{} = menu, held_role_ids) do
    held = MapSet.new(held_role_ids)

    (menu.options || [])
    |> Enum.take(@max_buttons)
    |> Enum.map(fn option -> toggle_button(menu, option, MapSet.member?(held, option.role_id)) end)
    |> Enum.chunk_every(@row_size)
    |> Enum.map(&ActionRow.action_row/1)
  end

  ## Internal

  defp toggle_button(%Menu{} = menu, option, held?) do
    mark = if held?, do: @held_mark, else: @unheld_mark
    style = if held?, do: ButtonStyle.success(), else: ButtonStyle.secondary()

    opts = [style: style]
    opts = if present?(option.emoji), do: [{:emoji, %{name: option.emoji}} | opts], else: opts

    Button.interaction_button("#{mark} #{option.label}", "rr:tog:#{menu.id}:#{option.role_id}", opts)
  end

  defp description(%Menu{} = menu) do
    intro = if present?(menu.description), do: menu.description <> "\n\n", else: ""

    lines =
      case menu.options || [] do
        [] -> "_No roles configured yet._"
        options -> options |> Enum.map(&option_line/1) |> Enum.join("\n")
      end

    intro <> lines <> "\n\nClick **Manage my roles** to pick yours."
  end

  defp option_line(option) do
    prefix = if present?(option.emoji), do: option.emoji <> " ", else: ""
    "#{prefix}<@&#{option.role_id}> — #{option.label}"
  end

  defp present?(nil), do: false
  defp present?(value) when is_binary(value), do: String.trim(value) != ""
end
