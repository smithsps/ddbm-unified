defmodule DdbmWeb.BettingLive do
  use DdbmWeb, :live_view

  alias Ddbm.{Betting, Economy, Discord}

  @impl true
  def mount(_params, _session, socket) do
    current_user = socket.assigns.current_user

    if current_user do
      guild_id = to_string(Application.get_env(:ddbm_discord, :guild_id))

      if connected?(socket), do: Betting.subscribe()

      socket =
        socket
        |> assign(:page_title, "Betting")
        |> assign(:guild_id, guild_id)
        |> stream_configure(:matches, dom_id: &"match-#{&1.id}")
        |> stream_configure(:history, dom_id: &"history-#{&1.id}")
        |> load_data()

      {:ok, socket}
    else
      {:ok, push_navigate(socket, to: ~p"/")}
    end
  end

  @impl true
  def handle_info({:match_changed, _match_id, guild_id}, socket) do
    if guild_id == socket.assigns.guild_id do
      {:noreply, load_data(socket)}
    else
      {:noreply, socket}
    end
  end

  def handle_info(_msg, socket), do: {:noreply, socket}

  @impl true
  def handle_event("place_bet", %{"bet" => params}, socket) do
    %{"match_id" => match_id, "side" => side, "amount" => amount_str} = params
    user_id = socket.assigns.current_user.discord_id

    with {mid, ""} <- Integer.parse(to_string(match_id)),
         match when not is_nil(match) <- Betting.get_match(mid),
         {amount, ""} <- Integer.parse(String.trim(amount_str)) do
      case Betting.place_bet(match, user_id, side, amount) do
        {:ok, _bet} ->
          {:noreply,
           socket
           |> put_flash(:info, "Bet placed: #{amount} on #{String.upcase(side)}.")
           |> load_data()}

        {:error, reason} ->
          {:noreply, put_flash(socket, :error, error_message(reason))}
      end
    else
      _ ->
        {:noreply, put_flash(socket, :error, "Please pick a match and a positive whole amount.")}
    end
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user}>
      <div class="max-w-5xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <h1 class="text-3xl font-bold text-base-content mb-6">Betting</h1>

        <%!-- Coin summary --%>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-4 mb-8">
          <div class="p-6 rounded-xl bg-base-100 shadow-sm">
            <div class="text-4xl mb-2">🪙</div>
            <div class="text-3xl font-bold text-base-content">{@balance}</div>
            <div class="text-sm text-base-content/60">Coin balance</div>
          </div>
          <div class="p-6 rounded-xl bg-base-100 shadow-sm">
            <div class="text-4xl mb-2">🎲</div>
            <div class="text-3xl font-bold text-base-content">{@remaining_allowance}</div>
            <div class="text-sm text-base-content/60">Remaining bet allowance today</div>
          </div>
          <div class="p-6 rounded-xl bg-base-100 shadow-sm" id="pool-balance-card">
            <div class="text-4xl mb-2">🏦</div>
            <div class="text-3xl font-bold text-base-content">{@pool_balance}</div>
            <div class="text-sm text-base-content/60">Overflow pool</div>
          </div>
        </div>

        <%!-- Place a bet --%>
        <div class="mb-8 p-6 rounded-xl bg-base-100 shadow-sm">
          <h2 class="text-xl font-bold text-base-content mb-4">Place a bet</h2>
          <%= if @open_matches == [] do %>
            <p class="text-base-content/60">No open matches to bet on right now.</p>
          <% else %>
            <.form
              for={@bet_form}
              id="bet-form"
              phx-submit="place_bet"
              class="grid grid-cols-1 sm:grid-cols-4 gap-3 items-end"
            >
              <div class="sm:col-span-2">
                <label class="block text-xs font-medium text-base-content/60 mb-1">Match</label>
                <select name="bet[match_id]" class="select select-bordered w-full">
                  <option
                    :for={m <- @open_matches}
                    value={m.id}
                    selected={m.id == @bet_form.params["match_id"]}
                  >
                    ##{m.id} — {m.title}
                  </option>
                </select>
              </div>
              <div>
                <label class="block text-xs font-medium text-base-content/60 mb-1">Side</label>
                <select name="bet[side]" class="select select-bordered w-full">
                  <option value="win">WIN</option>
                  <option value="lose">LOSE</option>
                </select>
              </div>
              <div>
                <label class="block text-xs font-medium text-base-content/60 mb-1">Amount</label>
                <input
                  type="number"
                  name="bet[amount]"
                  min="1"
                  placeholder="100"
                  class="input input-bordered w-full"
                />
              </div>
              <div class="sm:col-span-4">
                <button type="submit" class="btn btn-primary" id="place-bet-button">Place bet</button>
              </div>
            </.form>
          <% end %>
        </div>

        <%!-- Active matches --%>
        <div class="mb-8">
          <h2 class="text-xl font-bold text-base-content mb-4">Active matches</h2>
          <div id="matches" phx-update="stream" class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div
              id="no-active-matches"
              class="hidden only:block p-8 text-center rounded-lg bg-base-100 shadow-sm text-base-content/60"
            >
              No active matches.
            </div>
            <.match_card :for={{id, match} <- @streams.matches} id={id} match={match} />
          </div>
        </div>

        <%!-- History --%>
        <div>
          <h2 class="text-xl font-bold text-base-content mb-4">History</h2>
          <div id="history" phx-update="stream" class="space-y-3">
            <div
              id="no-history"
              class="hidden only:block p-8 text-center rounded-lg bg-base-100 shadow-sm text-base-content/60"
            >
              No resolved matches yet.
            </div>
            <.history_row :for={{id, match} <- @streams.history} id={id} match={match} />
          </div>
        </div>
      </div>
    </Layouts.app>
    """
  end

  attr :id, :string, required: true
  attr :match, :map, required: true

  defp match_card(assigns) do
    ~H"""
    <div id={@id} class="p-5 rounded-xl bg-base-100 shadow-sm">
      <div class="flex items-start justify-between mb-2">
        <h3 class="font-bold text-lg text-base-content">{@match.title}</h3>
        <span class={[
          "text-xs px-2 py-1 rounded-full",
          @match.status_class
        ]}>
          {@match.status_label}
        </span>
      </div>
      <p class="text-sm text-base-content/60 mb-3">
        <%= if @match.subject_name do %>
          Subject: {@match.subject_name} ·
        <% end %>
        by {@match.creator_name}
      </p>
      <div
        :if={@match.your_bet}
        id={"your-bet-#{@match.your_bet.id}"}
        class="mb-3 rounded-lg border border-primary/30 bg-primary/10 px-3 py-2 text-sm"
      >
        <span class="font-semibold">Your bet:</span>
        {@match.your_bet.amount} on {String.upcase(@match.your_bet.side)} · estimated {@match.your_bet.estimated_total} total if it wins
      </div>
      <div class="grid grid-cols-2 gap-3">
        <div class="p-3 rounded-lg bg-success/10">
          <div class="text-xs font-medium text-success uppercase">✅ Win — {@match.win_total}</div>
          <div class="text-xs text-base-content/70 mt-1 whitespace-pre-line">{@match.win_names}</div>
        </div>
        <div class="p-3 rounded-lg bg-error/10">
          <div class="text-xs font-medium text-error uppercase">❌ Lose — {@match.lose_total}</div>
          <div class="text-xs text-base-content/70 mt-1 whitespace-pre-line">{@match.lose_names}</div>
        </div>
      </div>
    </div>
    """
  end

  attr :id, :string, required: true
  attr :match, :map, required: true

  defp history_row(assigns) do
    ~H"""
    <div id={@id} class="p-4 rounded-lg bg-base-100 shadow-sm flex items-center justify-between">
      <div>
        <div class="font-semibold text-base-content">{@match.title}</div>
        <div class="text-xs text-base-content/60">by {@match.creator_name}</div>
      </div>
      <div class="text-right">
        <span class={["text-sm font-bold px-2 py-1 rounded", @match.status_class]}>
          {@match.status_label}
        </span>
      </div>
    </div>
    """
  end

  ## Data loading

  defp load_data(socket) do
    guild_id = socket.assigns.guild_id
    user_id = socket.assigns.current_user.discord_id

    active = Betting.list_active_matches(guild_id)
    history = Betting.list_matches(guild_id, ["resolved", "canceled"])
    user_bets = Betting.user_bets_by_match(user_id, Enum.map(active, & &1.id))

    open_matches =
      active
      |> Enum.filter(&(&1.state == "open" and not Betting.locked?(&1)))
      |> Enum.map(&%{id: &1.id, title: &1.title})

    default_match_id = open_matches |> List.first() |> then(&(&1 && to_string(&1.id)))

    socket
    |> assign(:balance, Economy.balance(user_id))
    |> assign(:remaining_allowance, Betting.remaining_daily_allowance(user_id))
    |> assign(:pool_balance, Economy.pool_balance(guild_id))
    |> assign(:open_matches, open_matches)
    |> assign(
      :bet_form,
      to_form(%{"match_id" => default_match_id, "side" => "win", "amount" => ""}, as: :bet)
    )
    |> stream(
      :matches,
      Enum.map(active, &decorate(&1, guild_id, Map.get(user_bets, &1.id))),
      reset: true
    )
    |> stream(:history, Enum.map(history, &decorate(&1, guild_id, nil)), reset: true)
  end

  defp decorate(match, guild_id, user_bet) do
    bets = match.bets || []
    {win_bets, lose_bets} = Enum.split_with(bets, &(&1.side == "win"))

    your_bet =
      if user_bet do
        estimate = Betting.potential_payout(match, user_bet)

        %{
          id: user_bet.id,
          side: user_bet.side,
          amount: user_bet.amount,
          estimated_total: estimate.total
        }
      end

    %{
      id: match.id,
      title: match.title,
      creator_name: display_name(match.created_by, guild_id),
      subject_name: match.subject_discord_id && display_name(match.subject_discord_id, guild_id),
      win_total: sum_amounts(win_bets),
      lose_total: sum_amounts(lose_bets),
      win_names: names(win_bets, guild_id),
      lose_names: names(lose_bets, guild_id),
      your_bet: your_bet,
      status_label: status_label(match),
      status_class: status_class(match)
    }
  end

  defp sum_amounts(bets), do: bets |> Enum.map(& &1.amount) |> Enum.sum()

  defp names([], _guild_id), do: "—"

  defp names(bets, guild_id) do
    bets
    |> Enum.map(fn bet -> "#{display_name(bet.user_id, guild_id)} (#{bet.amount})" end)
    |> Enum.join("\n")
  end

  defp display_name(discord_id, guild_id) do
    Discord.get_display_name(discord_id, guild_id) || "User #{discord_id}"
  end

  defp status_label(%{state: "open"} = match) do
    if Betting.locked?(match), do: "Closing", else: "Open"
  end

  defp status_label(%{state: "locked"} = match) do
    if Betting.pending_confirmation?(match), do: "Pending confirm", else: "Locked"
  end

  defp status_label(%{state: "resolved", outcome: outcome}),
    do: "Resolved: #{String.upcase(outcome)}"

  defp status_label(%{state: "canceled"}), do: "Canceled"

  defp status_class(%{state: "open"} = match) do
    if Betting.locked?(match),
      do: "bg-warning/20 text-warning",
      else: "bg-success/20 text-success"
  end

  defp status_class(%{state: "locked"}), do: "bg-warning/20 text-warning"
  defp status_class(%{state: "resolved"}), do: "bg-base-300 text-base-content/70"
  defp status_class(%{state: "canceled"}), do: "bg-base-300 text-base-content/70"

  ## Errors (mirror the Discord copy)

  defp error_message(reason) do
    case reason do
      :locked -> "Betting is closed for this match."
      :invalid_amount -> "Please enter a positive whole-number amount."
      :over_match_cap -> "That's over the per-bet limit."
      :over_daily_cap -> "That would exceed your daily betting allowance."
      :subject_must_bet_win -> "You can only bet on yourself to win."
      :already_bet -> "You've already placed a bet on this match."
      :insufficient_balance -> "You don't have enough coins for that bet."
      :invalid_side -> "Pick win or lose."
      _ -> "Could not place that bet."
    end
  end
end
