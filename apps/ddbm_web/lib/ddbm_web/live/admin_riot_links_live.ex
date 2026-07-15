defmodule DdbmWeb.AdminRiotLinksLive do
  use DdbmWeb, :live_view

  alias Ddbm.Lolstats
  alias Ddbm.Lolstats.RiotLink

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
          |> assign(:page_title, "Admin - Riot Links")
          |> assign(:form, empty_form())
          |> assign(:link_count, 0)
          |> stream_configure(:links, dom_id: &"riot-link-#{&1.id}")
          |> load_links()

        {:ok, socket}
    end
  end

  @impl true
  def handle_event("save", %{"link" => params}, socket) do
    attrs = %{
      discord_user_id: String.trim(params["discord_user_id"] || ""),
      display_name: String.trim(params["display_name"] || "")
    }

    case Lolstats.upsert_link(attrs) do
      {:ok, link} ->
        socket =
          socket
          |> put_flash(:info, "Saved link for #{link.display_name}.")
          |> assign(:form, empty_form())
          |> load_links()

        {:noreply, socket}

      {:error, %Ecto.Changeset{} = changeset} ->
        errors =
          changeset.errors
          |> Enum.map(fn {field, {msg, _opts}} -> "#{field} #{msg}" end)
          |> Enum.join(", ")

        {:noreply, put_flash(socket, :error, "Could not save link: #{errors}.")}
    end
  end

  @impl true
  def handle_event("toggle", %{"id" => id}, socket) do
    link = Lolstats.get_link!(id)
    {:ok, _} = Lolstats.set_enabled(link, not link.enabled)
    {:noreply, load_links(socket)}
  end

  @impl true
  def handle_event("delete", %{"id" => id}, socket) do
    link = Lolstats.get_link!(id)
    {:ok, _} = Lolstats.delete_link(link)

    socket =
      socket
      |> put_flash(:info, "Deleted link for #{link.display_name}.")
      |> load_links()

    {:noreply, socket}
  end

  @impl true
  def handle_event("sync", %{"id" => id}, socket) do
    link = Lolstats.get_link!(id)

    socket =
      case Lolstats.sync_puuids(link) do
        {:ok, updated} ->
          count = length(RiotLink.puuid_list(updated))

          socket
          |> put_flash(:info, "Synced #{count} account(s) for #{updated.display_name}.")
          |> load_links()

        {:error, reason} ->
          put_flash(socket, :error, "Could not sync puuids: #{inspect(reason)}.")
      end

    {:noreply, socket}
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user}>
      <div class="max-w-5xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <div class="flex items-center justify-between mb-8">
          <div>
            <h1 class="text-3xl font-bold text-base-content flex items-center gap-2">
              <span class="text-4xl">🎮</span> Riot Links
            </h1>
            <p class="text-base-content/60 mt-1">
              Discord ↔ Riot account links used by auto-betting
            </p>
          </div>
          <.link navigate={~p"/admin"} class="btn btn-ghost">← Admin panel</.link>
        </div>

        <%!-- Add / update link --%>
        <div class="mb-8 p-6 rounded-xl bg-base-100 shadow-sm">
          <h2 class="text-xl font-bold text-base-content mb-4">Add or update a link</h2>
          <.form
            for={@form}
            id="riot-link-form"
            phx-submit="save"
            class="grid grid-cols-1 sm:grid-cols-3 gap-3 items-end"
          >
            <div>
              <label class="block text-xs font-medium text-base-content/60 mb-1">
                Discord user ID
              </label>
              <input
                type="text"
                name="link[discord_user_id]"
                value={@form.params["discord_user_id"]}
                placeholder="e.g. 123456789012345678"
                class="input input-bordered w-full"
              />
            </div>
            <div>
              <label class="block text-xs font-medium text-base-content/60 mb-1">
                Display name (lolstats)
              </label>
              <input
                type="text"
                name="link[display_name]"
                value={@form.params["display_name"]}
                placeholder="e.g. Simon"
                class="input input-bordered w-full"
              />
            </div>
            <div>
              <button type="submit" class="btn btn-primary" id="save-link-button">Save link</button>
            </div>
          </.form>
          <p class="text-xs text-base-content/50 mt-3">
            After saving, use <span class="font-medium">Sync</span>
            to pull the player's Riot account puuids from lolstats.
          </p>
        </div>

        <%!-- Links table --%>
        <div class="p-6 rounded-xl bg-base-100 shadow-sm">
          <h2 class="text-xl font-bold text-base-content mb-4">Links ({@link_count})</h2>
          <%= if @link_count == 0 do %>
            <p class="text-base-content/60" id="no-riot-links">No links yet.</p>
          <% else %>
            <div class="overflow-x-auto">
              <table class="table w-full">
                <thead>
                  <tr>
                    <th>Display name</th>
                    <th>Discord ID</th>
                    <th>Accounts</th>
                    <th>Status</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody id="riot-links" phx-update="stream">
                  <tr :for={{id, link} <- @streams.links} id={id}>
                    <td class="font-medium">{link.display_name}</td>
                    <td class="font-mono text-xs">{link.discord_user_id}</td>
                    <td>{link.puuid_count} puuid(s)</td>
                    <td>
                      <span class={[
                        "text-xs px-2 py-1 rounded-full",
                        link.enabled && "bg-success/20 text-success",
                        !link.enabled && "bg-base-300 text-base-content/60"
                      ]}>
                        {if link.enabled, do: "Enabled", else: "Disabled"}
                      </span>
                    </td>
                    <td class="text-right space-x-1">
                      <button
                        phx-click="sync"
                        phx-value-id={link.id}
                        class="btn btn-ghost btn-xs"
                        id={"sync-link-#{link.id}"}
                      >
                        Sync
                      </button>
                      <button
                        phx-click="toggle"
                        phx-value-id={link.id}
                        class="btn btn-ghost btn-xs"
                        id={"toggle-link-#{link.id}"}
                      >
                        {if link.enabled, do: "Disable", else: "Enable"}
                      </button>
                      <button
                        phx-click="delete"
                        phx-value-id={link.id}
                        data-confirm="Delete this link?"
                        class="btn btn-ghost btn-xs text-error"
                        id={"delete-link-#{link.id}"}
                      >
                        Delete
                      </button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          <% end %>
        </div>
      </div>
    </Layouts.app>
    """
  end

  ## Internal

  defp empty_form do
    to_form(%{"discord_user_id" => "", "display_name" => ""}, as: :link)
  end

  defp load_links(socket) do
    links = Lolstats.list_links()

    decorated =
      Enum.map(links, fn link ->
        %{
          id: link.id,
          discord_user_id: link.discord_user_id,
          display_name: link.display_name,
          enabled: link.enabled,
          puuid_count: length(RiotLink.puuid_list(link))
        }
      end)

    socket
    |> assign(:link_count, length(decorated))
    |> stream(:links, decorated, reset: true)
  end
end
