defmodule DdbmWeb.AdminRoleMenusLive do
  use DdbmWeb, :live_view

  alias Ddbm.RoleMenus

  @impl true
  def mount(_params, _session, socket) do
    current_user = socket.assigns.current_user

    cond do
      # Not logged in at all
      is_nil(current_user) ->
        socket =
          socket
          |> put_flash(:error, "You must be logged in to access the admin panel.")
          |> push_navigate(to: ~p"/")

        {:ok, socket}

      # Logged in but not authorized
      not Ddbm.Admin.admin?(current_user.discord_id) ->
        socket =
          socket
          |> put_flash(:error, "You are not authorized to access the admin panel.")
          |> push_navigate(to: ~p"/dashboard")

        {:ok, socket}

      # Authorized admin
      true ->
        socket =
          socket
          |> assign(:page_title, "Admin - Role Menus")
          |> assign(:guild_id, Application.get_env(:ddbm_discord, :guild_id, ""))
          |> load_available_roles()
          |> assign(:form, empty_menu_form())
          |> assign(:menu_count, 0)
          |> stream_configure(:menus, dom_id: &"role-menu-#{&1.id}")
          |> load_menus()

        {:ok, socket}
    end
  end

  @impl true
  def handle_event("create_menu", %{"menu" => params}, socket) do
    attrs = %{
      guild_id: to_string(socket.assigns.guild_id),
      channel_id: String.trim(params["channel_id"] || ""),
      title: String.trim(params["title"] || ""),
      description: String.trim(params["description"] || "")
    }

    case RoleMenus.create_menu(attrs) do
      {:ok, menu} ->
        socket =
          socket
          |> put_flash(:info, "Created menu \"#{menu.title}\".")
          |> assign(:form, empty_menu_form())
          |> load_menus()

        {:noreply, socket}

      {:error, %Ecto.Changeset{} = changeset} ->
        {:noreply, put_flash(socket, :error, "Could not create menu: #{errors(changeset)}.")}
    end
  end

  @impl true
  def handle_event("delete_menu", %{"id" => id}, socket) do
    menu = RoleMenus.get_menu!(id)
    {:ok, _} = RoleMenus.delete_menu(menu)

    socket =
      socket
      |> put_flash(:info, "Deleted menu \"#{menu.title}\".")
      |> load_menus()

    {:noreply, socket}
  end

  @impl true
  def handle_event("post_menu", %{"id" => id}, socket) do
    menu = RoleMenus.get_menu!(id)
    {:ok, _} = RoleMenus.post_menu(menu)

    {:noreply, put_flash(socket, :info, "Posting \"#{menu.title}\" to Discord…")}
  end

  @impl true
  def handle_event("add_option", %{"menu_id" => menu_id, "option" => params}, socket) do
    menu = RoleMenus.get_menu!(menu_id)
    role_id = String.trim(params["role_id"] || "")
    label = String.trim(params["label"] || "")

    attrs = %{
      role_id: role_id,
      label: if(label == "", do: role_name(socket.assigns.available_roles, role_id), else: label),
      emoji: String.trim(params["emoji"] || "")
    }

    case RoleMenus.add_option(menu, attrs) do
      {:ok, _option} ->
        {:noreply, load_menus(socket)}

      {:error, %Ecto.Changeset{} = changeset} ->
        {:noreply, put_flash(socket, :error, "Could not add role: #{errors(changeset)}.")}
    end
  end

  @impl true
  def handle_event("delete_option", %{"id" => id}, socket) do
    option = Ddbm.Repo.get!(Ddbm.RoleMenus.Option, id)
    {:ok, _} = RoleMenus.delete_option(option)

    {:noreply, load_menus(socket)}
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user}>
      <div class="max-w-5xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <div class="flex items-center justify-between mb-8">
          <div>
            <h1 class="text-3xl font-bold text-base-content flex items-center gap-2">
              <span class="text-4xl">🎭</span> Role Menus
            </h1>
            <p class="text-base-content/60 mt-1">
              Self-service role menus posted to Discord
            </p>
          </div>
          <.link navigate={~p"/admin"} class="btn btn-ghost">← Admin panel</.link>
        </div>

        <%!-- Create menu --%>
        <div class="mb-8 p-6 rounded-xl bg-base-100 shadow-sm">
          <h2 class="text-xl font-bold text-base-content mb-4">Create a menu</h2>
          <.form for={@form} id="role-menu-form" phx-submit="create_menu" class="space-y-3">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label class="block text-xs font-medium text-base-content/60 mb-1">
                  Channel ID
                </label>
                <input
                  type="text"
                  name="menu[channel_id]"
                  value={@form.params["channel_id"]}
                  placeholder="e.g. 123456789012345678"
                  class="input input-bordered w-full"
                />
              </div>
              <div>
                <label class="block text-xs font-medium text-base-content/60 mb-1">Title</label>
                <input
                  type="text"
                  name="menu[title]"
                  value={@form.params["title"]}
                  placeholder="e.g. Chat Areas"
                  class="input input-bordered w-full"
                />
              </div>
            </div>
            <div>
              <label class="block text-xs font-medium text-base-content/60 mb-1">
                Description (optional)
              </label>
              <input
                type="text"
                name="menu[description]"
                value={@form.params["description"]}
                placeholder="Click a button to toggle a role"
                class="input input-bordered w-full"
              />
            </div>
            <button type="submit" class="btn btn-primary" id="create-menu-button">Create menu</button>
          </.form>
          <p class="text-xs text-base-content/50 mt-3">
            Add role options to a menu below, then <span class="font-medium">Post</span>
            it to Discord.
          </p>
        </div>

        <%!-- Menus --%>
        <div class="p-6 rounded-xl bg-base-100 shadow-sm">
          <h2 class="text-xl font-bold text-base-content mb-4">Menus ({@menu_count})</h2>
          <%= if @menu_count == 0 do %>
            <p class="text-base-content/60" id="no-role-menus">No menus yet.</p>
          <% else %>
            <div id="role-menus" phx-update="stream" class="space-y-6">
              <div
                :for={{id, menu} <- @streams.menus}
                id={id}
                class="p-4 rounded-lg border border-base-300"
              >
                <div class="flex items-start justify-between mb-3">
                  <div>
                    <div class="font-bold text-lg text-base-content">{menu.title}</div>
                    <div class="text-xs text-base-content/50 font-mono">
                      channel {menu.channel_id}
                      <span :if={menu.discord_message_id}>· message {menu.discord_message_id}</span>
                      <span :if={is_nil(menu.discord_message_id)}>· not posted yet</span>
                    </div>
                  </div>
                  <div class="space-x-1">
                    <button
                      phx-click="post_menu"
                      phx-value-id={menu.id}
                      class="btn btn-primary btn-xs"
                      id={"post-menu-#{menu.id}"}
                    >
                      {if menu.discord_message_id, do: "Update in Discord", else: "Post to Discord"}
                    </button>
                    <button
                      phx-click="delete_menu"
                      phx-value-id={menu.id}
                      data-confirm="Delete this menu?"
                      class="btn btn-ghost btn-xs text-error"
                      id={"delete-menu-#{menu.id}"}
                    >
                      Delete
                    </button>
                  </div>
                </div>

                <%!-- Options --%>
                <%= if menu.options == [] do %>
                  <p class="text-sm text-base-content/50 mb-3" id={"no-options-#{menu.id}"}>
                    No roles yet.
                  </p>
                <% else %>
                  <ul class="mb-3 space-y-1">
                    <li
                      :for={option <- menu.options}
                      id={"role-option-#{option.id}"}
                      class="flex items-center justify-between text-sm"
                    >
                      <span>
                        <span :if={option.emoji}>{option.emoji}</span>
                        <span class="font-medium">{option.label}</span>
                        <span class="text-xs text-base-content/50 font-mono">({option.role_id})</span>
                      </span>
                      <button
                        phx-click="delete_option"
                        phx-value-id={option.id}
                        class="btn btn-ghost btn-xs text-error"
                        id={"delete-option-#{option.id}"}
                      >
                        Remove
                      </button>
                    </li>
                  </ul>
                <% end %>

                <%!-- Add option --%>
                <form
                  phx-submit="add_option"
                  id={"add-option-form-#{menu.id}"}
                  class="grid grid-cols-1 sm:grid-cols-4 gap-2 items-end"
                >
                  <input type="hidden" name="menu_id" value={menu.id} />
                  <div>
                    <label class="block text-xs font-medium text-base-content/60 mb-1">
                      Discord role
                    </label>
                    <select
                      name="option[role_id]"
                      class="select select-bordered select-sm w-full"
                      disabled={@available_roles == []}
                      required
                    >
                      <option value="">Choose a role…</option>
                      <option :for={role <- @available_roles} value={role.id}>
                        {role.name}
                      </option>
                    </select>
                  </div>
                  <div>
                    <label class="block text-xs font-medium text-base-content/60 mb-1">
                      Label (optional)
                    </label>
                    <input
                      type="text"
                      name="option[label]"
                      placeholder="Defaults to role name"
                      class="input input-bordered input-sm w-full"
                    />
                  </div>
                  <div>
                    <label class="block text-xs font-medium text-base-content/60 mb-1">Emoji</label>
                    <input
                      type="text"
                      name="option[emoji]"
                      placeholder="🥖"
                      class="input input-bordered input-sm w-full"
                    />
                  </div>
                  <button type="submit" class="btn btn-secondary btn-sm">Add role</button>
                </form>
                <p :if={@role_load_error} class="text-xs text-error mt-2">
                  Discord roles could not be loaded. Refresh after the bot reconnects.
                </p>
              </div>
            </div>
          <% end %>
        </div>
      </div>
    </Layouts.app>
    """
  end

  ## Internal

  defp empty_menu_form do
    to_form(%{"channel_id" => "", "title" => "", "description" => ""}, as: :menu)
  end

  defp load_available_roles(socket) do
    case RoleMenus.list_available_roles(socket.assigns.guild_id) do
      {:ok, roles} -> assign(socket, available_roles: roles, role_load_error: false)
      {:error, _reason} -> assign(socket, available_roles: [], role_load_error: true)
    end
  end

  defp role_name(roles, role_id) do
    case Enum.find(roles, &(&1.id == role_id)) do
      nil -> ""
      role -> role.name
    end
  end

  defp errors(changeset) do
    changeset.errors
    |> Enum.map(fn {field, {msg, _opts}} -> "#{field} #{msg}" end)
    |> Enum.join(", ")
  end

  defp load_menus(socket) do
    menus = RoleMenus.list_menus()

    socket
    |> assign(:menu_count, length(menus))
    |> stream(:menus, menus, reset: true)
  end
end
