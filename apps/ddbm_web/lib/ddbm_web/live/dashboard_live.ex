defmodule DdbmWeb.DashboardLive do
  use DdbmWeb, :live_view

  alias Ddbm.{Discord, Tokens}
  alias Ddbm.Tokens.Token
  alias Ddbm.Economy
  import DdbmWeb.TokenComponents

  @impl true
  def mount(_params, _session, socket) do
    current_user = socket.assigns.current_user

    if current_user do
      # Get user's token balances
      balances = Tokens.get_user_balances(current_user.discord_id)

      # Get recent transactions
      recent_transactions =
        current_user.discord_id
        |> Tokens.get_transactions_by_user()
        |> Enum.take(10)

      # Calculate stats via SQL aggregates (no full-table loads)
      total_received = Tokens.total_received(current_user.discord_id)
      total_given = Tokens.total_given(current_user.discord_id)

      socket =
        socket
        |> assign(:page_title, "Dashboard")
        |> assign(:balances, balances)
        |> assign(:recent_transactions, recent_transactions)
        |> assign(:total_received, total_received)
        |> assign(:total_given, total_given)
        |> assign(:all_tokens, Token.all())
        |> assign(:coin_balance, Economy.balance(current_user.discord_id))
        |> assign(:daily_claimed, Economy.daily_claimed?(current_user.discord_id))
        |> assign(:selected_token, List.first(Token.all()).id)
        |> assign(:search_query, "")
        |> assign(:search_results, [])
        |> assign(:selected_user, nil)
        |> assign(:showing_results, false)
        |> load_rate_limits()

      {:ok, socket}
    else
      {:ok, push_navigate(socket, to: ~p"/")}
    end
  end

  @impl true
  def handle_event("claim_daily", _params, socket) do
    user_id = socket.assigns.current_user.discord_id

    case Economy.claim_daily(user_id) do
      {:ok, entry} ->
        {:noreply,
         socket
         |> put_flash(:info, "Claimed #{entry.amount} coins!")
         |> assign(:coin_balance, Economy.balance(user_id))
         |> assign(:daily_claimed, true)}

      {:error, :already_claimed} ->
        {:noreply,
         socket
         |> put_flash(:error, "You've already claimed your daily coins today.")
         |> assign(:daily_claimed, true)}
    end
  end

  def handle_event("select_token", %{"token" => token_id}, socket),
    do: {:noreply, socket |> assign(:selected_token, token_id) |> load_rate_limits()}

  def handle_event("search_users", %{"query" => query}, socket) do
    guild_id = Application.get_env(:ddbm_discord, :guild_id)

    results =
      if String.length(query) >= 2 and guild_id,
        do:
          Discord.search_members(query, guild_id)
          |> Enum.reject(&(&1.discord_id == socket.assigns.current_user.discord_id)),
        else: []

    {:noreply,
     socket
     |> assign(:search_query, query)
     |> assign(:search_results, results)
     |> assign(:showing_results, true)}
  end

  def handle_event("select_user", %{"member_id" => member_id}, socket) do
    member =
      Discord.get_member(member_id, Application.get_env(:ddbm_discord, :guild_id))
      |> Discord.add_avatar_url()

    {:noreply,
     socket
     |> assign(:selected_user, member)
     |> assign(:search_query, member.display_name || member.username)
     |> assign(:showing_results, false)}
  end

  def handle_event("clear_user", _params, socket),
    do:
      {:noreply,
       socket
       |> assign(:selected_user, nil)
       |> assign(:search_query, "")
       |> assign(:search_results, [])
       |> assign(:showing_results, false)}

  def handle_event("give_token", _params, %{assigns: %{selected_user: nil}} = socket),
    do: {:noreply, put_flash(socket, :error, "Please select a user first.")}

  def handle_event("give_token", _params, socket) do
    case Tokens.give_token(
           socket.assigns.current_user.discord_id,
           socket.assigns.selected_user.discord_id,
           socket.assigns.selected_token,
           1
         ) do
      {:ok, _} ->
        user_id = socket.assigns.current_user.discord_id

        {:noreply,
         socket
         |> put_flash(
           :info,
           "Successfully gave 1 #{Token.get(socket.assigns.selected_token).name} to #{socket.assigns.selected_user.display_name || socket.assigns.selected_user.username}!"
         )
         |> assign(:selected_user, nil)
         |> assign(:search_query, "")
         |> assign(:search_results, [])
         |> assign(:balances, Tokens.get_user_balances(user_id))
         |> assign(
           :recent_transactions,
           Tokens.get_transactions_by_user(user_id) |> Enum.take(10)
         )
         |> load_rate_limits()}

      {:error, {:daily_limit, _, limit}} ->
        {:noreply,
         put_flash(
           socket,
           :error,
           "Daily limit reached! You can only give #{limit} #{Token.get(socket.assigns.selected_token).plural} per day."
         )}

      {:error, {:weekly_limit, _, limit}} ->
        {:noreply,
         put_flash(
           socket,
           :error,
           "Weekly limit reached! You can only give #{limit} #{Token.get(socket.assigns.selected_token).plural} per week."
         )}

      {:error, :cannot_give_to_self} ->
        {:noreply, put_flash(socket, :error, "You cannot give tokens to yourself.")}

      {:error, _} ->
        {:noreply, put_flash(socket, :error, "Failed to give token. Please try again.")}
    end
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user} current_path={assigns[:current_path]}>
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <%!-- User Profile Card --%>
        <div class="mb-8 p-6 rounded-xl bg-base-100 shadow-sm">
          <div class="flex items-center gap-4">
            <.user_avatar user={@current_user} size="xl" />
            <div>
              <h1 class="text-3xl font-bold text-base-content mb-1">
                Welcome, {@current_user.discord_username}!
              </h1>
              <p class="text-base-content/60">
                Last login: {format_datetime(@current_user.last_login_at)}
              </p>
            </div>
          </div>
        </div>

        <div id="give-token-section" class="card bg-base-100 shadow-sm mb-8">
          <div class="card-body">
            <h2 class="card-title">Give a token</h2>
            <div class="flex gap-2">
              <button
                :for={token <- @all_tokens}
                type="button"
                phx-click="select_token"
                phx-value-token={token.id}
                class={["btn btn-sm", @selected_token == token.id && "btn-primary"]}
              >
                {token.icon} {token.name}
              </button>
            </div>
            <div :if={@rate_limits}>
              <.rate_limit_indicator
                :if={@rate_limits.daily_limit}
                token={@selected_token}
                used={@rate_limits.daily_used}
                limit={@rate_limits.daily_limit}
              /><.rate_limit_indicator
                :if={@rate_limits.weekly_limit}
                token={@selected_token}
                used={@rate_limits.weekly_used}
                limit={@rate_limits.weekly_limit}
                period="weekly"
              />
            </div>
            <.member_picker
              id="give-member"
              query={@search_query}
              results={@search_results}
              selected={@selected_user}
              search_event="search_users"
              select_event="select_user"
              clear_event="clear_user"
              placeholder="Search by username..."
              show_results={@showing_results}
              show_empty
            />
            <button
              id="give-token-button"
              type="button"
              phx-click="give_token"
              disabled={!@selected_user || !@rate_limits.can_give}
              class={["btn", @selected_user && @rate_limits.can_give && "btn-primary"]}
            >
              Give {Token.get(@selected_token).name}
            </button>
          </div>
        </div>

        <%!-- Token Balance Cards --%>
        <div class="mb-8">
          <h2 class="text-xl font-bold text-base-content mb-4">Your Token Balances</h2>
          <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-4">
            <.token_balance_card
              :for={token <- @all_tokens}
              token={token.id}
              balance={Map.get(@balances, token.id, 0)}
            />
          </div>
        </div>

        <%!-- Coin Balance --%>
        <div class="mb-8">
          <h2 class="text-xl font-bold text-base-content mb-4">Coins</h2>
          <div class="p-6 rounded-xl bg-base-100 shadow-sm flex items-center justify-between flex-wrap gap-4">
            <div class="flex items-center gap-4">
              <div class="text-5xl">🪙</div>
              <div>
                <div class="text-3xl font-bold text-base-content">{@coin_balance}</div>
                <div class="text-sm text-base-content/60">Coin balance</div>
              </div>
            </div>
            <div>
              <%= if @daily_claimed do %>
                <button class="btn btn-disabled" disabled id="claim-daily-button">
                  Daily claimed ✓
                </button>
              <% else %>
                <button phx-click="claim_daily" class="btn btn-primary" id="claim-daily-button">
                  Claim daily coins
                </button>
              <% end %>
              <.link navigate={~p"/betting"} class="btn btn-ghost ml-2">Go to Betting →</.link>
            </div>
          </div>
        </div>

        <%!-- Recent Transactions --%>
        <div>
          <div class="flex items-center justify-between mb-4">
            <h2 class="text-2xl font-bold text-base-content">Recent Activity</h2>
            <.link
              navigate={~p"/tokens/log"}
              class="text-sm text-primary hover:text-primary/80"
            >
              View all →
            </.link>
          </div>

          <%= if @recent_transactions == [] do %>
            <.empty_state icon="🎁" title="No transactions yet">
              Start giving or receiving tokens to see activity here!
            </.empty_state>
          <% else %>
            <div class="space-y-3">
              <.transaction_row
                :for={transaction <- @recent_transactions}
                transaction={transaction}
                current_user_id={@current_user.discord_id}
              />
            </div>
          <% end %>
        </div>
      </div>
    </Layouts.app>
    """
  end

  defp load_rate_limits(socket),
    do:
      assign(
        socket,
        :rate_limits,
        Tokens.get_rate_limit_status(
          socket.assigns.current_user.discord_id,
          socket.assigns.selected_token
        )
      )
end
