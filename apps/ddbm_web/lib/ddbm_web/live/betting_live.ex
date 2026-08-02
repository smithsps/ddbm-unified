defmodule DdbmWeb.BettingLive do
  use DdbmWeb, :live_view

  alias Ddbm.{Betting, Economy, Discord}
  alias Ddbm.Betting.Records
  alias Ddbm.Riot.Champions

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
           |> put_flash(:info, "Bet placed: #{amount} on #{Betting.side_label(match, side)}.")
           |> load_data()}

        {:error, reason} ->
          {:noreply, put_flash(socket, :error, error_message(reason))}
      end
    else
      _ ->
        {:noreply, put_flash(socket, :error, "Please pick a match and a positive whole amount.")}
    end
  end

  def handle_event("select_match", %{"bet" => params}, socket) do
    labels = selected_labels(socket.assigns.open_matches, params["match_id"])
    {:noreply, socket |> assign(:bet_form, to_form(params, as: :bet)) |> assign(labels)}
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user}>
      <div class="max-w-5xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
        <h1 class="text-3xl font-bold text-base-content mb-6">Betting</h1>

        <%!-- Coin summary --%>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4 mb-8">
          <div class="p-6 rounded-xl bg-base-100 shadow-sm">
            <div class="text-4xl mb-2">🪙</div>
            <div class="text-3xl font-bold text-base-content">{@balance}</div>
            <div class="text-sm text-base-content/60">Coin balance</div>
          </div>
          <div class="p-6 rounded-xl bg-base-100 shadow-sm" id="pool-balance-card">
            <div class="text-4xl mb-2">🏦</div>
            <div class="text-3xl font-bold text-base-content">{@pool_balance}</div>
            <div class="text-sm text-base-content/60">Overflow pool</div>
          </div>
        </div>

        <%!-- Authoritative Riot betting records --%>
        <div class="mb-8" id="betting-records">
          <h2 class="text-xl font-bold text-base-content mb-4">Betting records</h2>
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-4">
            <div
              :for={record <- @record_holders}
              id={"betting-record-#{record.record}"}
              class="p-5 rounded-xl bg-base-100 shadow-sm"
            >
              <div class="text-2xl mb-1">{record.icon}</div>
              <div class="font-bold text-base-content">{record.label}</div>
              <div class="text-primary font-semibold">{record.holder_name}</div>
              <div class="text-xs text-base-content/60 mt-1">{record.metric}</div>
            </div>
          </div>
          <p :if={@record_holders == []} class="text-sm text-base-content/60">
            Records appear after enough authoritative Riot bets have settled.
          </p>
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
              phx-change="select_match"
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
                  <option value="win">{@win_label}</option>
                  <option value="lose">{@lose_label}</option>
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
        <.status_badge label={@match.status_label} class={@match.status_class} />
      </div>
      <p class="text-sm text-base-content/60 mb-3">
        <%= if @match.subject_names do %>
          {if @match.subject_count == 1, do: "Subject", else: "Subjects"}: {@match.subject_names} ·
        <% end %>
        by {@match.creator_name}
      </p>
      <div
        :if={@match.streak}
        id={"match-streak-#{@match.id}"}
        class={[
          "mb-3 inline-flex items-center gap-1 rounded-full bg-warning/20 text-warning text-xs font-semibold px-2 py-1"
        ]}
      >
        🔥 {@match.streak.count}-game {@match.streak.word} streak · {@match.streak.bonus_label} pays {@match.streak.multiplier_label}×
      </div>
      <div
        :if={@match.your_bet}
        id={"your-bet-#{@match.your_bet.id}"}
        class="mb-3 rounded-lg border border-primary/30 bg-primary/10 px-3 py-2 text-sm"
      >
        <span class="font-semibold">Your bet:</span>
        {@match.your_bet.amount} on {@match.your_bet.label} · estimated {@match.your_bet.estimated_total} total if it wins
      </div>
      <div class="grid grid-cols-2 gap-3">
        <div class="p-3 rounded-lg bg-success/10">
          <div class="text-xs font-medium text-success uppercase">
            ✅ {@match.win_label} — {@match.win_total}
          </div>
          <div class="text-xs text-base-content/70 mt-1 whitespace-pre-line">{@match.win_names}</div>
        </div>
        <div class="p-3 rounded-lg bg-error/10">
          <div class="text-xs font-medium text-error uppercase">
            ❌ {@match.lose_label} — {@match.lose_total}
          </div>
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
        <.status_badge label={@match.status_label} class={@match.status_class} />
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
    record_holders = Records.list_holders(guild_id)

    open_matches =
      active
      |> Enum.filter(&(&1.state == "open" and not Betting.locked?(&1)))
      |> Enum.map(
        &%{
          id: &1.id,
          title: &1.title,
          win_label: Betting.side_label(&1, "win"),
          lose_label: Betting.side_label(&1, "lose")
        }
      )

    default_match_id = open_matches |> List.first() |> then(&(&1 && to_string(&1.id)))

    socket
    |> assign(:balance, Economy.balance(user_id))
    |> assign(:pool_balance, Economy.pool_balance(guild_id))
    |> assign(:record_holders, Enum.map(record_holders, &decorate_record(&1, guild_id)))
    |> assign(:open_matches, open_matches)
    |> assign(selected_labels(open_matches, default_match_id))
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
          label: Betting.side_label(match, user_bet.side),
          amount: user_bet.amount,
          estimated_total: estimate.total
        }
      end

    %{
      id: match.id,
      title: match.title,
      creator_name: display_name(match.created_by, guild_id),
      subject_names: subject_names(match, guild_id),
      subject_count: length(Betting.subject_discord_ids(match)),
      win_label: Betting.side_label(match, "win"),
      lose_label: Betting.side_label(match, "lose"),
      win_total: sum_amounts(win_bets),
      lose_total: sum_amounts(lose_bets),
      win_names: names(win_bets, guild_id),
      lose_names: names(lose_bets, guild_id),
      your_bet: your_bet,
      streak: streak_info(match),
      status_label: status_label(match),
      status_class: status_class(match)
    }
  end

  defp sum_amounts(bets), do: bets |> Enum.map(& &1.amount) |> Enum.sum()

  defp selected_labels(matches, id) do
    case Enum.find(matches, &(to_string(&1.id) == to_string(id))) do
      nil -> %{win_label: "WIN", lose_label: "LOSE"}
      match -> %{win_label: match.win_label, lose_label: match.lose_label}
    end
  end

  defp subject_names(%{subjects: subjects} = match, guild_id) when is_list(subjects) do
    case subjects do
      [] -> legacy_subject_names(match, guild_id)
      subjects -> subjects |> Enum.map(&subject_name(&1, guild_id)) |> Enum.join(" & ")
    end
  end

  defp subject_names(match, guild_id), do: legacy_subject_names(match, guild_id)

  defp subject_name(subject, guild_id) do
    name =
      Discord.get_display_name(subject.discord_user_id, guild_id) || subject.display_name ||
        "User #{subject.discord_user_id}"

    if subject.champion_id,
      do: "#{name} (#{Champions.display_name(subject.champion_id)})",
      else: name
  end

  defp legacy_subject_names(match, guild_id) do
    match
    |> Betting.subject_discord_ids()
    |> Enum.map(&display_name(&1, guild_id))
    |> Enum.join(" & ")
    |> case do
      "" -> nil
      names -> names
    end
  end

  defp names([], _guild_id), do: "—"

  defp names(bets, guild_id) do
    bets
    |> Enum.map(fn bet -> "#{display_name(bet.user_id, guild_id)} (#{bet.amount})" end)
    |> Enum.join("\n")
  end

  defp display_name(discord_id, guild_id) do
    Discord.get_display_name(discord_id, guild_id) || "User #{discord_id}"
  end

  defp decorate_record(holder, guild_id) do
    {icon, label, metric} =
      case holder.record do
        "oracle" ->
          wins = holder.details["recent_wins"] || 0
          picks = holder.details["recent_picks"] || 0
          {"🔮", "Betting Oracle", "#{wins}/#{picks} correct in latest picks"}

        "hot_hand" ->
          {"🔥", "Betting Hot Hand", "#{holder.metric}-pick active win streak"}

        "high_roller" ->
          {"💰", "Betting High Roller", "+#{holder.metric} coins net profit"}
      end

    %{
      record: holder.record,
      icon: icon,
      label: label,
      holder_name: display_name(holder.user_id, guild_id),
      metric: metric
    }
  end

  defp streak_info(%{streak_outcome: o, streak_count: c, streak_multiplier_bps: bps} = match)
       when o in ["win", "lose"] and bps > 1000 do
    %{
      count: c,
      word: streak_word(o),
      multiplier_label: multiplier_label(bps),
      bonus_label: Betting.side_label(match, opposite_side(o))
    }
  end

  defp streak_info(_match), do: nil
  defp streak_word("lose"), do: "loss"
  defp streak_word("win"), do: "win"
  defp opposite_side("lose"), do: "win"
  defp opposite_side("win"), do: "lose"

  defp multiplier_label(bps) do
    whole = div(bps, 1000)
    frac = rem(bps, 1000)

    if frac == 0 do
      "#{whole}"
    else
      fraction =
        frac |> Integer.to_string() |> String.pad_leading(3, "0") |> String.trim_trailing("0")

      "#{whole}.#{fraction}"
    end
  end

  defp status_label(%{state: "open"} = match) do
    if Betting.locked?(match), do: "Closing", else: "Open"
  end

  defp status_label(%{state: "locked"} = match) do
    if Betting.pending_confirmation?(match), do: "Pending confirm", else: "Locked"
  end

  defp status_label(%{state: "resolved", outcome: outcome} = match),
    do: "Resolved: #{Betting.side_label(match, outcome)}"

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
      :subject_must_bet_win -> "You can only bet on yourself to win."
      :already_bet -> "You've already placed a bet on this match."
      :insufficient_balance -> "You don't have enough coins for that bet."
      :invalid_side -> "Pick one of the two options."
      _ -> "Could not place that bet."
    end
  end
end
