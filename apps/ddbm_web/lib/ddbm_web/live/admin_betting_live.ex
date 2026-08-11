defmodule DdbmWeb.AdminBettingLive do
  use DdbmWeb, :live_view
  import DdbmWeb.AdminComponents

  alias Ddbm.{Betting, Discord}
  alias DdbmWeb.AdminAccess

  @impl true
  def mount(_params, _session, socket) do
    case AdminAccess.require_admin(socket) do
      {:error, socket} ->
        {:ok, socket}

      {:ok, socket} ->
        if connected?(socket), do: Betting.subscribe()

        socket =
          socket
          |> assign(:page_title, "Admin - Betting")
          |> assign(:guild_id, Application.get_env(:ddbm_discord, :guild_id, "") |> to_string())
          |> assign(:form, market_form())
          |> stream_configure(:active_matches, dom_id: &"admin-match-#{&1.id}")
          |> stream_configure(:history, dom_id: &"admin-history-#{&1.id}")
          |> load_matches()

        {:ok, socket}
    end
  end

  @impl true
  def handle_event("create_market", %{"market" => params}, socket) do
    with {:ok, locks_in} <- parse_locks_in(params["locks_in"]),
         {:ok, match} <-
           Betting.open_match(%{
             type: params["type"],
             guild_id: socket.assigns.guild_id,
             title: blank_to_nil(params["title"]),
             created_by: socket.assigns.current_user.discord_id,
             subject_discord_id: blank_to_nil(params["subject_discord_id"]),
             locks_in_minutes: locks_in,
             option_win_label: blank_to_nil(params["option_win_label"]),
             option_lose_label: blank_to_nil(params["option_lose_label"])
           }) do
      {:noreply,
       socket
       |> put_flash(:info, "Opened match ##{match.id}.")
       |> assign(:form, market_form())
       |> load_matches()}
    else
      {:error, reason} ->
        {:noreply, put_flash(socket, :error, "Could not open market: #{error_message(reason)}")}
    end
  end

  def handle_event("market_changed", %{"market" => params}, socket) do
    {:noreply, assign(socket, :form, market_form(params))}
  end

  def handle_event("manage", %{"id" => id, "action" => action}, socket) do
    actor = socket.assigns.current_user.discord_id

    result =
      with match when not is_nil(match) <- Betting.get_match(id),
           true <- match.guild_id == socket.assigns.guild_id do
        manage(match, action, actor)
      else
        _ -> {:error, :not_found}
      end

    case result do
      {:ok, _match} ->
        {:noreply, socket |> put_flash(:info, success_message(action)) |> load_matches()}

      {:ok, _state, _match} ->
        {:noreply, socket |> put_flash(:info, success_message(action)) |> load_matches()}

      {:error, reason} ->
        {:noreply, put_flash(socket, :error, "Could not update match: #{error_message(reason)}")}
    end
  end

  @impl true
  def handle_info({:match_changed, _match_id, guild_id}, socket) do
    if guild_id == socket.assigns.guild_id,
      do: {:noreply, load_matches(socket)},
      else: {:noreply, socket}
  end

  def handle_info(_message, socket), do: {:noreply, socket}

  defp manage(match, "lock", actor), do: Betting.lock_match(match, actor)
  defp manage(match, "resolve_win", actor), do: Betting.admin_resolve_match(match, "win", actor)
  defp manage(match, "resolve_lose", actor), do: Betting.admin_resolve_match(match, "lose", actor)
  defp manage(match, "confirm", actor), do: Betting.confirm_resolution(match, actor)
  defp manage(match, "cancel", actor), do: Betting.cancel_match(match, actor)
  defp manage(_match, _action, _actor), do: {:error, :invalid_action}

  defp load_matches(socket) do
    guild_id = socket.assigns.guild_id

    active =
      guild_id
      |> Betting.list_active_matches()
      |> Enum.map(&decorate(&1, guild_id))

    history =
      guild_id
      |> Betting.list_matches(["resolved", "canceled"])
      |> Enum.take(25)
      |> Enum.map(&decorate(&1, guild_id))

    socket
    |> assign(:active_count, length(active))
    |> stream(:active_matches, active, reset: true)
    |> stream(:history, history, reset: true)
  end

  defp decorate(match, guild_id) do
    subjects =
      match
      |> Betting.subject_discord_ids()
      |> Enum.map(&display_name(&1, guild_id))
      |> Enum.join(" & ")

    {win_bets, lose_bets} = Enum.split_with(match.bets || [], &(&1.side == "win"))

    %{
      id: match.id,
      title: match.title,
      state: match.state,
      status: status(match),
      auto: match.auto,
      subjects: subjects,
      win_label: Betting.side_label(match, "win"),
      lose_label: Betting.side_label(match, "lose"),
      win_total: sum(win_bets),
      lose_total: sum(lose_bets),
      bet_count: length(match.bets || []),
      pending_confirmation?: Betting.pending_confirmation?(match),
      can_lock?: match.state == "open" and not Betting.locked?(match),
      locks_at: match.locks_at,
      outcome: match.outcome
    }
  end

  defp sum(bets), do: bets |> Enum.map(& &1.amount) |> Enum.sum()

  defp display_name(id, guild_id), do: Discord.display_name(id, guild_id)

  defp status(match) do
    cond do
      Betting.pending_confirmation?(match) ->
        "Pending #{Betting.side_label(match, match.outcome)} confirmation"

      match.state == "open" and Betting.locked?(match) ->
        "Closing"

      match.state == "resolved" ->
        "Resolved #{Betting.side_label(match, match.outcome)}"

      true ->
        String.capitalize(match.state)
    end
  end

  defp market_form(
         params \\ %{
           "type" => "prop",
           "title" => "",
           "subject_discord_id" => "",
           "locks_in" => "10",
           "option_win_label" => "",
           "option_lose_label" => ""
         }
       ) do
    to_form(params, as: :market)
  end

  defp parse_locks_in(value) when is_binary(value) do
    case Integer.parse(String.trim(value)) do
      {minutes, ""} when minutes >= 0 -> {:ok, minutes}
      _ -> {:error, :invalid_locks_in}
    end
  end

  defp parse_locks_in(_), do: {:error, :invalid_locks_in}

  defp blank_to_nil(nil), do: nil
  defp blank_to_nil(value), do: if(String.trim(value) == "", do: nil, else: String.trim(value))

  defp success_message("lock"), do: "Betting locked."
  defp success_message("cancel"), do: "Match canceled and active bets refunded."
  defp success_message("confirm"), do: "Outcome confirmed and payouts completed."

  defp success_message(action) when action in ["resolve_win", "resolve_lose"],
    do: "Outcome resolved and payouts completed."

  defp error_message(:missing_title), do: "enter a title."
  defp error_message(:invalid_locks_in), do: "lock time must be zero or more whole minutes."
  defp error_message(:too_many_open_matches), do: "you already have too many open matches."
  defp error_message(:invalid_type), do: "unknown match type."
  defp error_message(:invalid_labels), do: "provide two different option labels (or neither)."
  defp error_message(:labels_not_allowed), do: "league matches are always WIN/LOSE."
  defp error_message(:tracking_requires_subject), do: "choose a League subject."
  defp error_message(:subject_not_linked), do: "the subject has no enabled Riot link."
  defp error_message(:subject_has_no_puuids), do: "the subject's Riot link has no accounts."
  defp error_message(:riot_unavailable), do: "Riot integration is unavailable."
  defp error_message(:tracked_lock_too_late), do: "League markets must lock within 5 minutes."
  defp error_message(:not_open), do: "the match is not open."
  defp error_message(:not_resolvable), do: "the match cannot be resolved."
  defp error_message(:not_cancelable), do: "the match cannot be canceled."
  defp error_message(:not_pending), do: "the match is not awaiting confirmation."
  defp error_message(:cannot_self_confirm), do: "the resolver cannot confirm their own result."
  defp error_message(:not_found), do: "match not found."

  defp error_message(%Ecto.Changeset{} = changeset),
    do: DdbmWeb.ChangesetErrors.to_sentence(changeset) <> "."

  defp error_message(reason), do: to_string(reason) <> "."

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user} current_path={assigns[:current_path]}>
      <.admin_shell
        active={:betting}
        title="Betting"
        subtitle="Create markets and manage locks, outcomes, payouts, and refunds"
        icon="🎲"
      >
        <section class="card bg-base-100 shadow-sm mb-8">
          <div class="card-body">
            <h2 class="card-title">Open a market</h2>
            <.form
              for={@form}
              id="admin-market-form"
              phx-submit="create_market"
              phx-change="market_changed"
              class="grid grid-cols-1 lg:grid-cols-4 gap-3 items-end"
            >
              <div>
                <label class="label"><span class="label-text">Type</span></label>
                <select name="market[type]" class="select select-bordered w-full">
                  <option value="prop" selected={@form.params["type"] == "prop"}>Prop</option>
                  <option value="league" selected={@form.params["type"] == "league"}>League</option>
                </select>
              </div>
              <div class="lg:col-span-2">
                <label class="label">
                  <span class="label-text">
                    {if @form.params["type"] == "league", do: "Title (optional)", else: "Question"}
                  </span>
                </label>
                <input
                  name="market[title]"
                  value={@form.params["title"]}
                  class="input input-bordered w-full"
                  placeholder="Will the squad win?"
                />
              </div>
              <div :if={@form.params["type"] == "league"}>
                <label class="label"><span class="label-text">Subject Discord ID</span></label>
                <input
                  name="market[subject_discord_id]"
                  value={@form.params["subject_discord_id"]}
                  class="input input-bordered w-full"
                  placeholder="Required"
                />
              </div>
              <div :if={@form.params["type"] == "prop"}>
                <label class="label"><span class="label-text">Option A</span></label>
                <input
                  name="market[option_win_label]"
                  value={@form.params["option_win_label"]}
                  class="input input-bordered w-full"
                  placeholder="YES"
                />
              </div>
              <div :if={@form.params["type"] == "prop"}>
                <label class="label"><span class="label-text">Option B</span></label>
                <input
                  name="market[option_lose_label]"
                  value={@form.params["option_lose_label"]}
                  class="input input-bordered w-full"
                  placeholder="NO"
                />
              </div>
              <div>
                <label class="label"><span class="label-text">Locks in minutes</span></label>
                <input
                  type="number"
                  min="0"
                  name="market[locks_in]"
                  value={@form.params["locks_in"]}
                  class="input input-bordered w-full"
                />
              </div>
              <button
                id="create-market-button"
                type="submit"
                class="btn btn-primary lg:col-span-4 justify-self-start"
              >
                Open market
              </button>
            </.form>
          </div>
        </section>

        <section class="mb-8">
          <h2 class="text-xl font-bold mb-4">Active markets ({@active_count})</h2>
          <div id="admin-active-matches" phx-update="stream" class="space-y-4">
            <div id="no-admin-active-matches" class="hidden only:block card bg-base-100 shadow-sm">
              <div class="card-body text-base-content/60">No active markets.</div>
            </div>
            <article
              :for={{id, match} <- @streams.active_matches}
              id={id}
              class="card bg-base-100 shadow-sm"
            >
              <div class="card-body gap-3">
                <div class="flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <h3 class="card-title">##{match.id} — {match.title}</h3>
                    <p :if={match.subjects != ""} class="text-sm text-base-content/60">
                      Subjects: {match.subjects}
                    </p>
                  </div>
                  <div class="badge badge-outline">{match.status}</div>
                </div>
                <div class="flex flex-wrap gap-4 text-sm">
                  <span>✅ {match.win_label}: <strong>{match.win_total}</strong></span>
                  <span>❌ {match.lose_label}: <strong>{match.lose_total}</strong></span>
                  <span>{match.bet_count} bets</span>
                  <span :if={match.auto}>🤖 Riot-managed</span>
                </div>
                <div class="flex flex-wrap gap-2">
                  <button
                    :if={match.can_lock?}
                    phx-click="manage"
                    phx-value-id={match.id}
                    phx-value-action="lock"
                    class="btn btn-sm"
                  >
                    Lock
                  </button>
                  <button
                    :if={match.pending_confirmation?}
                    phx-click="manage"
                    phx-value-id={match.id}
                    phx-value-action="confirm"
                    class="btn btn-sm btn-primary"
                  >
                    Confirm outcome
                  </button>
                  <button
                    phx-click="manage"
                    phx-value-id={match.id}
                    phx-value-action="resolve_win"
                    data-confirm={"Resolve #{match.win_label} and pay out immediately? No second confirmation is required."}
                    class="btn btn-sm btn-success"
                  >
                    Resolve {match.win_label}
                  </button>
                  <button
                    phx-click="manage"
                    phx-value-id={match.id}
                    phx-value-action="resolve_lose"
                    data-confirm={"Resolve #{match.lose_label} and pay out immediately? No second confirmation is required."}
                    class="btn btn-sm btn-error"
                  >
                    Resolve {match.lose_label}
                  </button>
                  <button
                    phx-click="manage"
                    phx-value-id={match.id}
                    phx-value-action="cancel"
                    data-confirm="Cancel this market and refund all active bets?"
                    class="btn btn-sm btn-ghost text-error"
                  >
                    Cancel & refund
                  </button>
                </div>
              </div>
            </article>
          </div>
        </section>

        <section>
          <h2 class="text-xl font-bold mb-4">Recent history</h2>
          <div
            id="admin-betting-history"
            phx-update="stream"
            class="divide-y divide-base-300 rounded-xl bg-base-100 shadow-sm"
          >
            <div
              :for={{id, match} <- @streams.history}
              id={id}
              class="p-4 flex items-center justify-between gap-3"
            >
              <div>
                <div class="font-semibold">##{match.id} — {match.title}</div>
                <div class="text-sm text-base-content/60">
                  {match.bet_count} bets · {match.win_label} {match.win_total} / {match.lose_label} {match.lose_total}
                </div>
              </div>
              <div class="badge badge-outline">{match.status}</div>
            </div>
          </div>
        </section>
      </.admin_shell>
    </Layouts.app>
    """
  end
end
