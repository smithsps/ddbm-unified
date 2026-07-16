defmodule DdbmWeb.AdminRiotLinksLive do
  use DdbmWeb, :live_view

  alias Ddbm.{Discord, Riot}

  @impl true
  def mount(_params, _session, socket) do
    case DdbmWeb.AdminAccess.require_admin(socket) do
      {:ok, socket} ->
        {:ok,
         socket
         |> assign(:page_title, "Admin - Riot Links")
         |> assign(:form, empty_form())
         |> assign(:search_query, "")
         |> assign(:search_results, [])
         |> assign(:selected_user, nil)
         |> assign(:showing_results, false)
         |> assign(:integration_available, Riot.integration_available?())
         |> stream_configure(:links, dom_id: &"riot-link-#{&1.id}")
         |> load_links()}

      {:error, socket} ->
        {:ok, socket}
    end
  end

  @impl true
  def handle_event("search_users", %{"query" => query}, socket) do
    guild_id = Application.get_env(:ddbm_discord, :guild_id)

    results =
      if String.length(query) >= 2 and guild_id,
        do: Discord.search_members(query, guild_id),
        else: []

    {:noreply,
     assign(socket, search_query: query, search_results: results, showing_results: true)}
  end

  def handle_event("select_user", %{"member_id" => id}, socket) do
    guild_id = Application.get_env(:ddbm_discord, :guild_id)

    case Discord.get_member(id, guild_id) do
      nil ->
        {:noreply, put_flash(socket, :error, "That Discord member is no longer available.")}

      member ->
        {:noreply,
         assign(socket,
           selected_user: Discord.add_avatar_url(member),
           search_query: member.display_name || member.username,
           showing_results: false
         )}
    end
  end

  def handle_event("clear_user", _, socket), do: {:noreply, reset_form(socket)}

  def handle_event("save", %{"link" => params}, socket) do
    case socket.assigns.selected_user do
      nil ->
        {:noreply, put_flash(socket, :error, "Select a Discord member first.")}

      member ->
        attrs = %{
          discord_user_id: member.discord_id,
          display_name: String.trim(params["display_name"] || "")
        }

        result =
          Riot.verify_and_upsert_link(
            attrs,
            params["game_name"] || "",
            params["tag_line"] || "",
            params["platform_id"] || "NA1"
          )

        {:noreply, handle_save_result(socket, result)}
    end
  end

  def handle_event("toggle_link", %{"id" => id}, socket) do
    link = Riot.get_link!(id)
    result = Riot.set_link_enabled(link, not link.enabled)
    {:noreply, result_socket(socket, result, "Link updated.")}
  end

  def handle_event("toggle_watch", %{"id" => id}, socket) do
    account = Riot.get_account!(id)
    result = Riot.set_auto_watch(account, not account.auto_watch)
    {:noreply, result_socket(socket, result, "Watch setting updated.")}
  end

  def handle_event("toggle_privacy", %{"id" => id}, socket) do
    account = Riot.get_account!(id)
    result = Riot.set_privacy_hidden(account, not account.privacy_hidden)
    {:noreply, result_socket(socket, result, "Privacy setting updated.")}
  end

  def handle_event("refresh_account", %{"id" => id}, socket) do
    {:noreply,
     result_socket(socket, Riot.refresh_account(Riot.get_account!(id)), "Riot ID refreshed.")}
  end

  def handle_event(
        "change_platform",
        %{"account_id" => id, "platform_id" => platform},
        socket
      ) do
    {:noreply,
     result_socket(
       socket,
       Riot.set_account_platform(Riot.get_account!(id), platform),
       "Account platform updated."
     )}
  end

  def handle_event("delete_account", %{"id" => id}, socket) do
    {:noreply,
     result_socket(socket, Riot.delete_account(Riot.get_account!(id)), "Riot account deleted.")}
  end

  def handle_event("delete_link", %{"id" => id}, socket) do
    {:noreply, result_socket(socket, Riot.delete_link(Riot.get_link!(id)), "Riot link deleted.")}
  end

  def handle_event("watch_all", _, socket) do
    {_count, nil} = Riot.watch_all_eligible()
    {:noreply, socket |> put_flash(:info, "Enabled every eligible watch slot.") |> load_links()}
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user}>
      <div class="max-w-6xl mx-auto px-4 py-8">
        <div class="flex items-start justify-between mb-8">
          <div>
            <h1 class="text-3xl font-bold">🎮 Riot Links</h1>
            <p class="text-base-content/60">Verified Riot IDs used for League market settlement</p>
          </div>
          <.link navigate={~p"/admin"} class="btn btn-ghost">← Admin panel</.link>
        </div>

        <div :if={!@integration_available} id="riot-unavailable" class="alert alert-warning mb-6">
          Riot integration is unavailable. Configure RIOT_API_KEY to verify accounts or use auto-resolution.
        </div>

        <div class="stats shadow mb-6">
          <div class="stat">
            <div class="stat-title">Watched accounts</div>
            <div id="riot-watch-budget" class="stat-value text-2xl">
              {@watched_count} / {@watch_limit}
            </div>
          </div>
        </div>
        <button
          id="watch-all-eligible"
          phx-click="watch_all"
          class="btn btn-sm mb-8"
          disabled={!@integration_available}
        >
          Watch all eligible accounts
        </button>

        <div class="p-6 rounded-xl bg-base-100 shadow-sm mb-8">
          <h2 class="text-xl font-bold mb-4">Add a verified Riot account</h2>
          <form phx-change="search_users" id="riot-member-search-form" class="relative mb-4">
            <input
              name="query"
              value={@search_query}
              placeholder="Search Discord member"
              class="input input-bordered w-full"
              autocomplete="off"
            />
            <div
              :if={@showing_results && @search_results != []}
              class="absolute z-10 bg-base-100 shadow w-full"
            >
              <button
                :for={member <- @search_results}
                type="button"
                phx-click="select_user"
                phx-value-member_id={member.discord_id}
                id={"select-riot-member-#{member.discord_id}"}
                class="block w-full text-left p-3 hover:bg-base-200"
              >
                {member.display_name || member.username}
              </button>
            </div>
          </form>

          <div :if={@selected_user} id="selected-riot-member" class="mb-4 flex justify-between">
            <span>{@selected_user.display_name || @selected_user.username}</span>
            <button phx-click="clear_user" class="btn btn-ghost btn-xs">Clear</button>
          </div>

          <.form
            for={@form}
            phx-submit="save"
            id="riot-link-form"
            class="grid grid-cols-1 md:grid-cols-4 gap-3"
          >
            <.input field={@form[:display_name]} label="Betting display label" />
            <.input field={@form[:game_name]} label="Riot game name" />
            <.input field={@form[:tag_line]} label="Tag line" />
            <.input
              field={@form[:platform_id]}
              type="select"
              label="Platform"
              options={Enum.map(Ddbm.Riot.RiotAccount.platforms(), &{&1, &1})}
            />
            <button
              id="save-link-button"
              class="btn btn-primary md:col-span-4"
              disabled={is_nil(@selected_user) || !@integration_available}
            >
              Verify and save
            </button>
          </.form>
        </div>

        <div id="riot-links" phx-update="stream" class="space-y-5">
          <div id="no-riot-links" class="hidden only:block text-base-content/60">
            No Riot links configured.
          </div>
          <div
            :for={{dom_id, link} <- @streams.links}
            id={dom_id}
            class="p-5 rounded-xl bg-base-100 shadow-sm"
          >
            <div class="flex justify-between gap-4 mb-4">
              <div>
                <h3 class="font-bold text-lg">{link.display_name}</h3>
                <p class="text-sm text-base-content/60">{link.member_name}</p>
              </div>
              <div class="space-x-2">
                <button
                  id={"toggle-link-#{link.id}"}
                  phx-click="toggle_link"
                  phx-value-id={link.id}
                  class="btn btn-xs"
                >
                  {if link.enabled, do: "Disable link", else: "Enable link"}
                </button>
                <button
                  id={"delete-link-#{link.id}"}
                  phx-click="delete_link"
                  phx-value-id={link.id}
                  data-confirm="Delete this link and every Riot account?"
                  class="btn btn-ghost btn-xs text-error"
                >
                  Delete link
                </button>
              </div>
            </div>

            <div
              :if={link.accounts == []}
              id={"riot-link-warning-#{link.id}"}
              class="alert alert-warning"
            >
              This migrated link has no Riot accounts.
            </div>
            <div
              :for={account <- link.accounts}
              id={"riot-account-#{account.id}"}
              class="border-t border-base-300 py-3 grid md:grid-cols-[1fr_auto] gap-3"
            >
              <div>
                <div class="font-medium">
                  {account.game_name || "PUUID-only migrated account"}<span :if={account.tag_line}>#{account.tag_line}</span>
                </div>
                <div class="text-xs text-base-content/60">
                  {account.platform_id} · {account.regional_route} · {account.spectator_status} · last poll {format_time(
                    account.last_checked_at
                  )}
                </div>
                <div :if={account.last_error} class="text-xs text-error">{account.last_error}</div>
              </div>
              <div class="flex flex-wrap gap-1">
                <form
                  id={"platform-form-account-#{account.id}"}
                  phx-change="change_platform"
                  class="contents"
                >
                  <input type="hidden" name="account_id" value={account.id} />
                  <select
                    id={"platform-account-#{account.id}"}
                    name="platform_id"
                    class="select select-bordered select-xs"
                    aria-label="League platform"
                  >
                    <option
                      :for={platform <- Ddbm.Riot.RiotAccount.platforms()}
                      value={platform}
                      selected={platform == account.platform_id}
                    >
                      {platform}
                    </option>
                  </select>
                </form>
                <button
                  id={"watch-account-#{account.id}"}
                  phx-click="toggle_watch"
                  phx-value-id={account.id}
                  class={["btn btn-xs", account.auto_watch && "btn-success"]}
                >
                  {if account.auto_watch, do: "Watched", else: "Watch"}
                </button>
                <button
                  id={"privacy-account-#{account.id}"}
                  phx-click="toggle_privacy"
                  phx-value-id={account.id}
                  class={["btn btn-xs", account.privacy_hidden && "btn-warning"]}
                >
                  {if account.privacy_hidden, do: "Privacy hidden", else: "Spectator visible"}
                </button>
                <button
                  id={"refresh-account-#{account.id}"}
                  phx-click="refresh_account"
                  phx-value-id={account.id}
                  class="btn btn-xs"
                  disabled={!@integration_available}
                >
                  Refresh
                </button>
                <button
                  id={"delete-account-#{account.id}"}
                  phx-click="delete_account"
                  phx-value-id={account.id}
                  class="btn btn-ghost btn-xs text-error"
                >
                  Delete
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Layouts.app>
    """
  end

  defp handle_save_result(socket, {:ok, {_link, _account}}),
    do:
      socket
      |> put_flash(:info, "Verified and saved Riot account.")
      |> reset_form()
      |> load_links()

  defp handle_save_result(socket, {:error, :not_found}),
    do: put_flash(socket, :error, "That Riot ID was not found.")

  defp handle_save_result(socket, {:error, :not_configured}),
    do: put_flash(socket, :error, "Riot integration is unavailable.")

  defp handle_save_result(socket, {:error, reason}),
    do: put_flash(socket, :error, "Could not save Riot account: #{error_text(reason)}")

  defp result_socket(socket, {:ok, _}, message),
    do: socket |> put_flash(:info, message) |> load_links()

  defp result_socket(socket, {:error, reason}, _),
    do: socket |> put_flash(:error, error_text(reason)) |> load_links()

  defp error_text(:watch_limit), do: "The 40-account watch budget would be exceeded."
  defp error_text(:privacy_hidden), do: "Privacy-hidden accounts cannot be watched."
  defp error_text(:not_found), do: "Riot could not find that account."

  defp error_text(%Ecto.Changeset{} = changeset),
    do:
      Enum.map_join(changeset.errors, ", ", fn {field, {message, _}} -> "#{field} #{message}" end)

  defp error_text(reason), do: inspect(reason)

  defp load_links(socket) do
    guild_id = Application.get_env(:ddbm_discord, :guild_id)

    links =
      Enum.map(Riot.list_links(), fn link ->
        %{
          id: link.id,
          display_name: link.display_name,
          enabled: link.enabled,
          member_name: Discord.get_display_name(link.discord_user_id, guild_id),
          accounts: Enum.sort_by(link.accounts, & &1.id)
        }
      end)

    socket
    |> assign(:watched_count, Riot.watched_count())
    |> assign(:watch_limit, Riot.watch_limit())
    |> stream(:links, links, reset: true)
  end

  defp empty_form,
    do:
      to_form(
        %{"display_name" => "", "game_name" => "", "tag_line" => "", "platform_id" => "NA1"},
        as: :link
      )

  defp reset_form(socket),
    do:
      assign(socket,
        form: empty_form(),
        selected_user: nil,
        search_query: "",
        search_results: [],
        showing_results: false
      )

  defp format_time(nil), do: "never"
  defp format_time(datetime), do: Calendar.strftime(datetime, "%Y-%m-%d %H:%M UTC")
end
