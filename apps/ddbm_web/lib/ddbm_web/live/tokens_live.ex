defmodule DdbmWeb.TokensLive do
  use DdbmWeb, :live_view

  alias Ddbm.{Discord, Economy, Tokens}
  alias Ddbm.Tokens.Token
  import DdbmWeb.TokenComponents

  @impl true
  def mount(_params, _session, socket) do
    if socket.assigns.current_user do
      socket =
        socket
        |> assign(:all_tokens, Token.all())
        |> assign(:loaded_tabs, MapSet.new())
        |> assign(:page, 1)
        |> assign(:per_page, 20)
        |> assign(:filter_token, nil)
        |> assign(:view_mode, :my_transactions)
        |> assign(:admin?, DdbmWeb.AdminAccess.admin?(socket.assigns.current_user))
        |> assign(:selected_filter_member, nil)
        |> assign(:member_search_query, "")
        |> assign(:member_search_count, 0)
        |> stream_configure(:transactions, dom_id: &"transaction-#{&1.id}")
        |> stream_configure(:member_search_results, dom_id: &"log-member-#{&1.discord_id}")
        |> stream(:member_search_results, [])

      {:ok, socket}
    else
      {:ok, push_navigate(socket, to: ~p"/")}
    end
  end

  @impl true
  def handle_params(_params, _url, socket) do
    {:noreply, load_tab(socket, socket.assigns.live_action)}
  end

  defp load_tab(socket, :leaderboard) do
    if MapSet.member?(socket.assigns.loaded_tabs, :leaderboard) do
      socket
    else
      selected_token = List.first(socket.assigns.all_tokens).id

      socket
      |> assign(:page_title, "Tokens")
      |> assign(:leaderboard_view, :tokens)
      |> assign(:selected_token, selected_token)
      |> assign(:leaderboard, decorate_entries(Tokens.get_token_leaderboard(selected_token)))
      |> assign(:coin_leaderboard, [])
      |> update(:loaded_tabs, &MapSet.put(&1, :leaderboard))
    end
  end

  defp load_tab(socket, :log) do
    if MapSet.member?(socket.assigns.loaded_tabs, :log) do
      socket
    else
      socket
      |> assign(:page_title, "Tokens")
      |> load_transactions()
      |> update(:loaded_tabs, &MapSet.put(&1, :log))
    end
  end

  @impl true
  def handle_event("select_token", %{"token" => token_id}, socket) do
    {:noreply,
     socket
     |> assign(:leaderboard_view, :tokens)
     |> assign(:selected_token, token_id)
     |> assign(:leaderboard, decorate_entries(Tokens.get_token_leaderboard(token_id)))}
  end

  def handle_event("select_coins", _params, socket) do
    entries =
      Economy.coin_leaderboard()
      |> Enum.map(fn %{user_id: user_id, balance: balance} ->
        %{
          user_id: user_id,
          balance: balance || 0,
          profit_loss: Map.get(Economy.betting_pl_by_user(), user_id, 0)
        }
      end)
      |> decorate_entries()

    {:noreply, socket |> assign(:leaderboard_view, :coins) |> assign(:coin_leaderboard, entries)}
  end

  def handle_event("toggle_view_mode", %{"mode" => mode}, socket) do
    mode = if mode == "all_transactions", do: :all_transactions, else: :my_transactions

    {:noreply,
     socket
     |> assign(:view_mode, mode)
     |> clear_member_filter()
     |> assign(:page, 1)
     |> load_transactions()}
  end

  def handle_event("search_log_members", params, socket) do
    if admin_event?(socket) do
      query = params["query"] || params["value"] || ""
      guild_id = Application.get_env(:ddbm_discord, :guild_id, "")

      results =
        if String.length(String.trim(query)) >= 2 and guild_id != "",
          do: Discord.search_members(query, guild_id),
          else: []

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
      case Discord.get_member(member_id, Application.get_env(:ddbm_discord, :guild_id, "")) do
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
    if admin_event?(socket),
      do: {:noreply, socket |> clear_member_filter() |> assign(:page, 1) |> load_transactions()},
      else: {:noreply, unauthorized_filter_event(socket)}
  end

  def handle_event("filter_token", %{"token" => token_id}, socket) do
    token = if token_id == "", do: nil, else: token_id
    {:noreply, socket |> assign(:filter_token, token) |> assign(:page, 1) |> load_transactions()}
  end

  def handle_event("next_page", _params, socket)
      when socket.assigns.page < socket.assigns.total_pages,
      do: {:noreply, socket |> update(:page, &(&1 + 1)) |> load_transactions()}

  def handle_event("next_page", _params, socket), do: {:noreply, socket}

  def handle_event("prev_page", _params, socket) when socket.assigns.page > 1,
    do: {:noreply, socket |> update(:page, &(&1 - 1)) |> load_transactions()}

  def handle_event("prev_page", _params, socket), do: {:noreply, socket}

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user} current_path={assigns[:current_path]}>
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <h1 class="text-3xl font-bold text-base-content mb-6">Tokens</h1>
        <.tab_strip id="tokens-tabs" class="mb-6">
          <:tab patch={~p"/tokens/leaderboard"} active={@live_action == :leaderboard}>
            Leaderboard
          </:tab>
          <:tab patch={~p"/tokens/log"} active={@live_action == :log}>Log</:tab>
        </.tab_strip>
        <.leaderboard_tab :if={@live_action == :leaderboard} {assigns} />
        <.log_tab :if={@live_action == :log} {assigns} />
      </div>
    </Layouts.app>
    """
  end

  defp leaderboard_tab(assigns) do
    ~H"""
    <.tab_strip id="leaderboard-type-tabs" class="mb-6">
      <:tab
        :for={token <- @all_tokens}
        event="select_token"
        params={%{token: token.id}}
        active={@leaderboard_view == :tokens && @selected_token == token.id}
      >
        {token.icon}
      </:tab>
      <:tab id="coins-tab" event="select_coins" active={@leaderboard_view == :coins}>🪙 Coins</:tab>
    </.tab_strip>
    <%= if @leaderboard_view == :coins do %>
      <.empty_state :if={@coin_leaderboard == []} icon="🪙" title="No coin activity yet" />
      <.leaderboard_table
        :if={@coin_leaderboard != []}
        id="coin-leaderboard"
        entries={@coin_leaderboard}
        current_user_id={@current_user.discord_id}
      >
        <:col :let={entry} label="🪙 Balance">{entry.balance}</:col>
        <:col :let={entry} label="Bet P/L">
          <span class={entry.profit_loss > 0 && "text-success"}>{format_pl(entry.profit_loss)}</span>
        </:col>
      </.leaderboard_table>
    <% else %>
      <.empty_state :if={@leaderboard == []} icon="🏆" title="No leaderboard data yet" />
      <.leaderboard_table
        :if={@leaderboard != []}
        id="token-leaderboard"
        entries={@leaderboard}
        current_user_id={@current_user.discord_id}
      >
        <:col :let={entry} label={"#{Token.get(@selected_token).icon} Total"}>{entry.total}</:col>
      </.leaderboard_table>
    <% end %>
    """
  end

  defp log_tab(assigns) do
    ~H"""
    <div class="mb-6 flex gap-4 items-center justify-between flex-wrap">
      <.tab_strip id="token-filter-tabs">
        <:tab event="filter_token" params={%{token: ""}} active={is_nil(@filter_token)}>
          All Tokens
        </:tab>
        <:tab
          :for={token <- @all_tokens}
          event="filter_token"
          params={%{token: token.id}}
          active={@filter_token == token.id}
        >
          {token.icon}
        </:tab>
      </.tab_strip>
      <.tab_strip id="transaction-view-tabs">
        <:tab
          event="toggle_view_mode"
          params={%{mode: "my_transactions"}}
          active={@view_mode == :my_transactions}
        >
          My Transactions
        </:tab>
        <:tab
          event="toggle_view_mode"
          params={%{mode: "all_transactions"}}
          active={@view_mode == :all_transactions}
        >
          All Transactions
        </:tab>
      </.tab_strip>
    </div>
    <div :if={@admin?} id="log-admin-member-filter" class="card bg-base-100 shadow-sm mb-6">
      <div class="card-body p-4">
        <.member_picker
          id="log-member"
          query={@member_search_query}
          results={@streams.member_search_results}
          selected={@selected_filter_member}
          search_event="search_log_members"
          select_event="select_log_member"
          clear_event="clear_log_member"
          search_trigger={:keyup}
          clear_label="Clear filter"
          clear_id="clear-log-member"
          show_results={@member_search_count > 0}
          stream_results
        />
      </div>
    </div>
    <.empty_state :if={@total_count == 0} icon="📜" title="No transactions found">
      Start giving or receiving tokens to see your history here!
    </.empty_state>
    <div :if={@total_count > 0} id="transactions" phx-update="stream" class="space-y-3 mb-6">
      <.transaction_row
        :for={{id, transaction} <- @streams.transactions}
        id={id}
        transaction={transaction}
        current_user_id={@current_user.discord_id}
      />
    </div>
    <div :if={@total_count > 0} class="flex items-center justify-between">
      <span class="text-sm text-base-content/60">
        Showing {@per_page * (@page - 1) + 1} to {min(@per_page * @page, @total_count)} of {@total_count} transactions
      </span>
      <div class="join">
        <button phx-click="prev_page" disabled={@page == 1} class="btn join-item">← Previous</button><span class="join-item px-4 py-2 bg-base-100">Page {@page} of {@total_pages}</span><button
          phx-click="next_page"
          disabled={@page == @total_pages}
          class="btn join-item"
        >Next →</button>
      </div>
    </div>
    """
  end

  defp decorate_entries(entries) do
    guild_id = Application.get_env(:ddbm_discord, :guild_id)

    Enum.map(entries, fn entry ->
      Map.merge(entry, %{
        display_name: Discord.display_name(entry.user_id, guild_id),
        avatar_url: Discord.get_avatar(entry.user_id, guild_id)
      })
    end)
  end

  defp format_pl(value) when value > 0, do: "+#{value}"
  defp format_pl(value), do: "#{value}"

  defp load_transactions(socket) do
    opts =
      [page: socket.assigns.page, per_page: socket.assigns.per_page]
      |> then(fn opts ->
        if socket.assigns.filter_token,
          do: Keyword.put(opts, :token, socket.assigns.filter_token),
          else: opts
      end)

    result =
      if socket.assigns.selected_filter_member,
        do:
          Tokens.get_transactions_by_user(
            socket.assigns.selected_filter_member.discord_id,
            Keyword.put(opts, :direction, :all)
          ),
        else:
          if(socket.assigns.view_mode == :my_transactions,
            do:
              Tokens.get_transactions_by_user(
                socket.assigns.current_user.discord_id,
                Keyword.put(opts, :direction, :all)
              ),
            else: Tokens.get_all_transactions(opts)
          )

    socket
    |> assign(:total_count, result.total_count)
    |> assign(:total_pages, result.total_pages)
    |> stream(:transactions, result.entries, reset: true)
  end

  defp clear_member_filter(socket),
    do:
      socket
      |> assign(:selected_filter_member, nil)
      |> assign(:member_search_query, "")
      |> assign(:member_search_count, 0)
      |> stream(:member_search_results, [], reset: true)

  defp admin_event?(socket),
    do: socket.assigns.admin? and DdbmWeb.AdminAccess.admin?(socket.assigns.current_user)

  defp unauthorized_filter_event(socket),
    do: put_flash(socket, :error, "You are not authorized to filter another member's token log.")
end
