defmodule DdbmWeb.AdminRiotLinksLive do
  use DdbmWeb, :live_view
  import DdbmWeb.AdminComponents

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
         |> assign(:editing_link_id, nil)
         |> assign(:rename_form, rename_form())
         |> assign(:adding_account_link_id, nil)
         |> assign(:add_account_form, add_account_form())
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

  def handle_event("edit_link", %{"id" => id}, socket) do
    link = Riot.get_link!(id)

    {:noreply,
     socket
     |> assign(
       editing_link_id: link.id,
       rename_form: rename_form(link.display_name)
     )
     |> load_links()}
  end

  def handle_event("cancel_rename", _, socket) do
    {:noreply,
     socket
     |> assign(editing_link_id: nil, rename_form: rename_form())
     |> load_links()}
  end

  def handle_event("rename_link", %{"rename" => params}, socket) do
    link = Riot.get_link!(socket.assigns.editing_link_id)
    result = Riot.rename_link(link, params["display_name"] || "")

    socket =
      if match?({:ok, _}, result),
        do: assign(socket, editing_link_id: nil, rename_form: rename_form()),
        else: socket

    {:noreply, result_socket(socket, result, "Link renamed.")}
  end

  def handle_event("show_add_account", %{"id" => id}, socket) do
    link = Riot.get_link!(id)

    {:noreply,
     socket
     |> assign(
       adding_account_link_id: link.id,
       add_account_form: add_account_form()
     )
     |> load_links()}
  end

  def handle_event("cancel_add_account", _, socket) do
    {:noreply,
     socket
     |> assign(adding_account_link_id: nil, add_account_form: add_account_form())
     |> load_links()}
  end

  def handle_event("add_account", %{"account" => params}, socket) do
    link = Riot.get_link!(socket.assigns.adding_account_link_id)

    result =
      Riot.add_account_by_riot_id(
        link,
        params["game_name"] || "",
        params["tag_line"] || "",
        params["platform_id"] || "NA1"
      )

    {:noreply, handle_add_account_result(socket, result)}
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
    <Layouts.app flash={@flash} current_user={@current_user} current_path={assigns[:current_path]}>
      <.admin_shell
        active={:riot_links}
        title="Riot Links"
        subtitle="Verified Riot IDs used for League market settlement"
        icon="🎮"
        max_width="max-w-6xl"
      >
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
          <.member_picker
            id="riot-member"
            query={@search_query}
            results={@search_results}
            selected={@selected_user}
            search_event="search_users"
            select_event="select_user"
            clear_event="clear_user"
            placeholder="Search Discord member"
            show_results={@showing_results}
            result_id={&"select-riot-member-#{&1.discord_id}"}
            class="mb-4"
          />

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
                  id={"edit-link-#{link.id}"}
                  phx-click="edit_link"
                  phx-value-id={link.id}
                  class="btn btn-xs"
                >
                  Edit
                </button>
                <button
                  id={"show-add-account-#{link.id}"}
                  phx-click="show_add_account"
                  phx-value-id={link.id}
                  class="btn btn-xs"
                  disabled={!@integration_available}
                >
                  Add account
                </button>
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

            <.form
              :if={@editing_link_id == link.id}
              for={@rename_form}
              phx-submit="rename_link"
              id={"rename-link-form-#{link.id}"}
              class="flex flex-col sm:flex-row gap-2 mb-4"
            >
              <.input field={@rename_form[:display_name]} label="Betting display label" />
              <div class="flex gap-2 sm:items-end">
                <button class="btn btn-primary btn-sm">Save</button>
                <button type="button" phx-click="cancel_rename" class="btn btn-ghost btn-sm">
                  Cancel
                </button>
              </div>
            </.form>

            <.form
              :if={@adding_account_link_id == link.id}
              for={@add_account_form}
              phx-submit="add_account"
              id={"add-account-form-#{link.id}"}
              class="grid grid-cols-1 md:grid-cols-3 gap-3 mb-4"
            >
              <.input field={@add_account_form[:game_name]} label="Riot game name" />
              <.input field={@add_account_form[:tag_line]} label="Tag line" />
              <.input
                field={@add_account_form[:platform_id]}
                type="select"
                label="Platform"
                options={Enum.map(Ddbm.Riot.RiotAccount.platforms(), &{&1, &1})}
              />
              <div class="flex gap-2 md:col-span-3">
                <button class="btn btn-primary btn-sm" disabled={!@integration_available}>
                  Verify and add
                </button>
                <button type="button" phx-click="cancel_add_account" class="btn btn-ghost btn-sm">
                  Cancel
                </button>
              </div>
            </.form>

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
      </.admin_shell>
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

  defp handle_add_account_result(socket, {:ok, _account}) do
    socket
    |> assign(adding_account_link_id: nil, add_account_form: add_account_form())
    |> put_flash(:info, "Verified and added Riot account.")
    |> load_links()
  end

  defp handle_add_account_result(socket, {:error, :not_found}),
    do: put_flash(socket, :error, "That Riot ID was not found.")

  defp handle_add_account_result(socket, {:error, :unsupported_platform}),
    do: put_flash(socket, :error, "That League platform is not supported.")

  defp handle_add_account_result(socket, {:error, :not_configured}),
    do: put_flash(socket, :error, "Riot integration is unavailable.")

  defp handle_add_account_result(socket, {:error, reason}),
    do: put_flash(socket, :error, "Could not add Riot account: #{error_text(reason)}")

  defp result_socket(socket, {:ok, _}, message),
    do: socket |> put_flash(:info, message) |> load_links()

  defp result_socket(socket, {:error, reason}, _),
    do: socket |> put_flash(:error, error_text(reason)) |> load_links()

  defp error_text(:watch_limit), do: "The 40-account watch budget would be exceeded."
  defp error_text(:privacy_hidden), do: "Privacy-hidden accounts cannot be watched."
  defp error_text(:not_found), do: "Riot could not find that account."
  defp error_text(:unsupported_platform), do: "That League platform is not supported."

  defp error_text(%Ecto.Changeset{} = changeset),
    do: DdbmWeb.ChangesetErrors.to_sentence(changeset)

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

  defp rename_form(display_name \\ ""),
    do: to_form(%{"display_name" => display_name}, as: :rename)

  defp add_account_form,
    do:
      to_form(
        %{"game_name" => "", "tag_line" => "", "platform_id" => "NA1"},
        as: :account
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
