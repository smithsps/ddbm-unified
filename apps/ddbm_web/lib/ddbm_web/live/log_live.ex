defmodule DdbmWeb.LogLive do
  use DdbmWeb, :live_view

  alias Ddbm.{Discord, Tokens}
  alias Ddbm.Tokens.Token
  import DdbmWeb.TokenComponents

  @impl true
  def mount(_params, _session, socket) do
    current_user = socket.assigns.current_user

    if current_user do
      socket =
        socket
        |> assign(:page_title, "Log")
        |> assign(:page, 1)
        |> assign(:per_page, 20)
        |> assign(:filter_token, nil)
        |> assign(:view_mode, :my_transactions)
        |> assign(:admin?, DdbmWeb.AdminAccess.admin?(current_user))
        |> assign(:selected_filter_member, nil)
        |> assign(:member_search_query, "")
        |> assign(:member_search_count, 0)
        |> assign(:all_tokens, Token.all())
        |> stream_configure(:transactions, dom_id: &"transaction-#{&1.id}")
        |> stream_configure(:member_search_results, dom_id: &"log-member-#{&1.discord_id}")
        |> stream(:member_search_results, [])
        |> load_transactions()

      {:ok, socket}
    else
      {:ok, push_navigate(socket, to: ~p"/")}
    end
  end

  @impl true
  def handle_event("toggle_view_mode", %{"mode" => mode}, socket) do
    new_mode = if mode == "all_transactions", do: :all_transactions, else: :my_transactions

    socket =
      socket
      |> assign(:view_mode, new_mode)
      |> clear_member_filter()
      |> assign(:page, 1)
      |> load_transactions()

    {:noreply, socket}
  end

  def handle_event("search_log_members", %{"query" => query}, socket) do
    if admin_event?(socket) do
      guild_id = Application.get_env(:ddbm_discord, :guild_id, "")

      results =
        if String.length(String.trim(query)) >= 2 and guild_id != "" do
          Discord.search_members(query, guild_id)
        else
          []
        end

      {:noreply,
       socket
       |> assign(:member_search_query, query)
       |> assign(:member_search_count, length(results))
       |> stream(:member_search_results, results, reset: true)}
    else
      {:noreply, unauthorized_filter_event(socket)}
    end
  end

  def handle_event("select_log_member", %{"member_id" => member_id}, socket) do
    if admin_event?(socket) do
      guild_id = Application.get_env(:ddbm_discord, :guild_id, "")

      case Discord.get_member(member_id, guild_id) do
        nil ->
          {:noreply, put_flash(socket, :error, "That member is no longer available.")}

        member ->
          member = Discord.add_avatar_url(member)

          {:noreply,
           socket
           |> assign(:selected_filter_member, member)
           |> assign(:member_search_query, member.display_name || member.username)
           |> assign(:member_search_count, 0)
           |> assign(:page, 1)
           |> stream(:member_search_results, [], reset: true)
           |> load_transactions()}
      end
    else
      {:noreply, unauthorized_filter_event(socket)}
    end
  end

  def handle_event("clear_log_member", _params, socket) do
    if admin_event?(socket) do
      {:noreply,
       socket
       |> clear_member_filter()
       |> assign(:page, 1)
       |> load_transactions()}
    else
      {:noreply, unauthorized_filter_event(socket)}
    end
  end

  @impl true
  def handle_event("filter_token", %{"token" => ""}, socket) do
    socket =
      socket
      |> assign(:filter_token, nil)
      |> assign(:page, 1)
      |> load_transactions()

    {:noreply, socket}
  end

  @impl true
  def handle_event("filter_token", %{"token" => token_id}, socket) do
    socket =
      socket
      |> assign(:filter_token, token_id)
      |> assign(:page, 1)
      |> load_transactions()

    {:noreply, socket}
  end

  @impl true
  def handle_event("next_page", _params, socket) do
    page = socket.assigns.page
    total_pages = socket.assigns.total_pages

    if page < total_pages do
      socket =
        socket
        |> assign(:page, page + 1)
        |> load_transactions()

      {:noreply, socket}
    else
      {:noreply, socket}
    end
  end

  @impl true
  def handle_event("prev_page", _params, socket) do
    page = socket.assigns.page

    if page > 1 do
      socket =
        socket
        |> assign(:page, page - 1)
        |> load_transactions()

      {:noreply, socket}
    else
      {:noreply, socket}
    end
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user}>
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <h1 class="text-3xl font-bold text-base-content mb-8">
          <%= if @selected_filter_member do %>
            Token Log for {@selected_filter_member.display_name || @selected_filter_member.username}
          <% else %>
            <%= if @view_mode == :my_transactions do %>
              My Token Log
            <% else %>
              All Token Activity
            <% end %>
          <% end %>
        </h1>

        <%!-- Filters --%>
        <div class="mb-6 flex gap-4 items-center justify-between">
          <div class="join shadow-sm">
            <button
              phx-click="filter_token"
              phx-value-token=""
              class={[
                "join-item px-4 py-2 font-medium transition-all",
                is_nil(@filter_token) &&
                  "bg-primary text-primary-content",
                !is_nil(@filter_token) &&
                  "bg-base-100 text-base-content hover:bg-base-300/50"
              ]}
            >
              All Tokens
            </button>
            <button
              :for={token <- @all_tokens}
              phx-click="filter_token"
              phx-value-token={token.id}
              class={[
                "join-item px-4 py-2 font-medium transition-all",
                @filter_token == token.id &&
                  "bg-primary text-primary-content",
                @filter_token != token.id &&
                  "bg-base-100 text-base-content hover:bg-base-300/50"
              ]}
            >
              {token.icon}
            </button>
          </div>

          <div class="join shadow-sm">
            <button
              phx-click="toggle_view_mode"
              phx-value-mode="my_transactions"
              class={[
                "join-item px-4 py-2 font-medium transition-all",
                @view_mode == :my_transactions &&
                  "bg-primary text-primary-content",
                @view_mode == :all_transactions &&
                  "bg-base-100 text-base-content hover:bg-base-300/50"
              ]}
            >
              My Transactions
            </button>
            <button
              phx-click="toggle_view_mode"
              phx-value-mode="all_transactions"
              class={[
                "join-item px-4 py-2 font-medium transition-all",
                @view_mode == :all_transactions &&
                  "bg-primary text-primary-content",
                @view_mode == :my_transactions &&
                  "bg-base-100 text-base-content hover:bg-base-300/50"
              ]}
            >
              All Transactions
            </button>
          </div>
        </div>

        <div :if={@admin?} id="log-admin-member-filter" class="card bg-base-100 shadow-sm mb-6">
          <div class="card-body p-4">
            <div class="flex items-center gap-2">
              <span class="font-medium">Admin user filter</span>
              <span class="text-sm text-base-content/60">Shows sent and received transactions</span>
            </div>

            <div :if={is_nil(@selected_filter_member)} class="relative">
              <input
                id="log-member-search"
                type="search"
                name="query"
                value={@member_search_query}
                placeholder="Search Discord members"
                class="input input-bordered w-full"
                phx-keyup="search_log_members"
                phx-debounce="200"
              />
              <div
                :if={@member_search_count > 0}
                id="log-member-results"
                phx-update="stream"
                class="menu bg-base-200 rounded-box mt-2 w-full"
              >
                <button
                  :for={{dom_id, member} <- @streams.member_search_results}
                  id={dom_id}
                  type="button"
                  phx-click="select_log_member"
                  phx-value-member_id={member.discord_id}
                  class="flex items-center gap-3 p-3 text-left hover:bg-base-300 rounded-lg"
                >
                  <img src={member.avatar_url} class="size-9 rounded-full" />
                  <span>{member.display_name || member.username}</span>
                </button>
              </div>
            </div>

            <div
              :if={@selected_filter_member}
              id="selected-log-member"
              class="flex items-center gap-3"
            >
              <img src={@selected_filter_member.avatar_url} class="size-10 rounded-full" />
              <span class="font-medium flex-1">
                {@selected_filter_member.display_name || @selected_filter_member.username}
              </span>
              <button
                id="clear-log-member"
                type="button"
                phx-click="clear_log_member"
                class="btn btn-ghost btn-sm"
              >
                Clear filter
              </button>
            </div>
          </div>
        </div>

        <%!-- Transactions List --%>
        <%= if @total_count == 0 do %>
          <div class="p-12 text-center rounded-lg bg-base-100 shadow-sm">
            <div class="text-6xl mb-4">📜</div>
            <p class="text-base-content/60 mb-2">No transactions found</p>
            <p class="text-sm text-base-content/50">
              <%= if @filter_token do %>
                Try changing your filter or <.link
                  phx-click="filter_token"
                  phx-value-token=""
                  class="text-primary hover:text-primary/80"
                >view all transactions</.link>.
              <% else %>
                Start giving or receiving tokens to see your history here!
              <% end %>
            </p>
          </div>
        <% else %>
          <div id="transactions" phx-update="stream" class="space-y-3 mb-6">
            <.transaction_row
              :for={{id, transaction} <- @streams.transactions}
              id={id}
              transaction={transaction}
              current_user_id={@current_user.discord_id}
            />
          </div>

          <%!-- Pagination --%>
          <div class="flex items-center justify-between">
            <div class="text-sm text-base-content/60">
              Showing {@per_page * (@page - 1) + 1} to {min(@per_page * @page, @total_count)} of {@total_count} transactions
            </div>
            <div class="flex gap-2">
              <button
                phx-click="prev_page"
                disabled={@page == 1}
                class={[
                  "px-4 py-2 rounded-lg font-medium transition-all shadow-sm",
                  @page == 1 &&
                    "bg-base-100 text-base-content/50 cursor-not-allowed",
                  @page > 1 &&
                    "bg-primary text-primary-content hover:bg-primary/90"
                ]}
              >
                ← Previous
              </button>
              <div class="px-4 py-2 bg-base-100 rounded-lg text-base-content shadow-sm">
                Page {@page} of {@total_pages}
              </div>
              <button
                phx-click="next_page"
                disabled={@page == @total_pages}
                class={[
                  "px-4 py-2 rounded-lg font-medium transition-all shadow-sm",
                  @page == @total_pages &&
                    "bg-base-100 text-base-content/50 cursor-not-allowed",
                  @page < @total_pages &&
                    "bg-primary text-primary-content hover:bg-primary/90"
                ]}
              >
                Next →
              </button>
            </div>
          </div>
        <% end %>
      </div>
    </Layouts.app>
    """
  end

  defp load_transactions(socket) do
    current_user = socket.assigns.current_user
    page = socket.assigns.page
    per_page = socket.assigns.per_page
    filter_token = socket.assigns.filter_token
    view_mode = socket.assigns.view_mode
    selected_member = socket.assigns.selected_filter_member

    opts = [
      page: page,
      per_page: per_page
    ]

    opts =
      if filter_token do
        Keyword.put(opts, :token, filter_token)
      else
        opts
      end

    result =
      cond do
        selected_member ->
          opts = Keyword.put(opts, :direction, :all)
          Tokens.get_transactions_by_user(selected_member.discord_id, opts)

        view_mode == :my_transactions ->
          opts = Keyword.put(opts, :direction, :all)
          Tokens.get_transactions_by_user(current_user.discord_id, opts)

        true ->
          Tokens.get_all_transactions(opts)
      end

    socket
    |> assign(:total_count, result.total_count)
    |> assign(:total_pages, result.total_pages)
    |> stream(:transactions, result.entries, reset: true)
  end

  defp clear_member_filter(socket) do
    socket
    |> assign(:selected_filter_member, nil)
    |> assign(:member_search_query, "")
    |> assign(:member_search_count, 0)
    |> stream(:member_search_results, [], reset: true)
  end

  defp admin_event?(socket) do
    socket.assigns.admin? and DdbmWeb.AdminAccess.admin?(socket.assigns.current_user)
  end

  defp unauthorized_filter_event(socket) do
    put_flash(socket, :error, "You are not authorized to filter another member's token log.")
  end
end
