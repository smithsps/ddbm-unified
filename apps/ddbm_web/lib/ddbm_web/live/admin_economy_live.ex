defmodule DdbmWeb.AdminEconomyLive do
  use DdbmWeb, :live_view
  import DdbmWeb.AdminComponents

  alias Ddbm.{Discord, Economy}
  alias DdbmWeb.AdminAccess

  @impl true
  def mount(_params, _session, socket) do
    case AdminAccess.require_admin(socket) do
      {:error, socket} ->
        {:ok, socket}

      {:ok, socket} ->
        socket =
          socket
          |> assign(:page_title, "Admin - Coin Economy")
          |> assign(:guild_id, Application.get_env(:ddbm_discord, :guild_id, ""))
          |> assign(:selected_member, nil)
          |> assign(:selected_balance, nil)
          |> assign(:preview_balance, nil)
          |> assign(:search_query, "")
          |> assign(:search_result_count, 0)
          |> assign(:form, adjustment_form())
          |> stream_configure(:search_results, dom_id: &"economy-member-#{&1.discord_id}")
          |> stream_configure(:adjustments, dom_id: &"admin-adjustment-#{&1.id}")
          |> stream(:search_results, [])
          |> load_adjustments()

        {:ok, socket}
    end
  end

  @impl true
  def handle_event("search_members", params, socket) do
    query = params["query"] || params["value"] || ""

    results =
      if String.length(String.trim(query)) >= 2 and socket.assigns.guild_id != "" do
        Discord.search_members(query, socket.assigns.guild_id)
      else
        []
      end

    {:noreply,
     socket
     |> assign(:search_query, query)
     |> assign(:search_result_count, length(results))
     |> stream(:search_results, results, reset: true)}
  end

  def handle_event("select_member", %{"member_id" => member_id}, socket) do
    case Discord.get_member(member_id, socket.assigns.guild_id) do
      nil ->
        {:noreply, put_flash(socket, :error, "That member is no longer available.")}

      member ->
        member = Discord.add_avatar_url(member)
        balance = Economy.balance(member.discord_id)

        {:noreply,
         socket
         |> assign(:selected_member, member)
         |> assign(:selected_balance, balance)
         |> assign(:preview_balance, balance)
         |> assign(:search_query, member.display_name || member.username)
         |> assign(:search_result_count, 0)
         |> stream(:search_results, [], reset: true)}
    end
  end

  def handle_event("clear_member", _params, socket) do
    {:noreply,
     socket
     |> assign(:selected_member, nil)
     |> assign(:selected_balance, nil)
     |> assign(:preview_balance, nil)
     |> assign(:search_query, "")
     |> assign(:search_result_count, 0)
     |> assign(:form, adjustment_form())
     |> stream(:search_results, [], reset: true)}
  end

  def handle_event("preview", %{"adjustment" => params}, socket) do
    amount = parse_amount(params["amount"])

    preview =
      if socket.assigns.selected_balance && amount do
        socket.assigns.selected_balance + amount
      end

    {:noreply,
     socket
     |> assign(:form, adjustment_form(params))
     |> assign(:preview_balance, preview)}
  end

  def handle_event("adjust", %{"adjustment" => params}, socket) do
    with %{discord_id: user_id} <- socket.assigns.selected_member,
         {:ok, amount} <- required_amount(params["amount"]),
         {:ok, _entry, new_balance} <-
           Economy.admin_adjust(
             user_id,
             amount,
             socket.assigns.current_user.discord_id,
             params["note"]
           ) do
      {:noreply,
       socket
       |> put_flash(:info, "Coin balance adjusted successfully.")
       |> assign(:selected_balance, new_balance)
       |> assign(:preview_balance, new_balance)
       |> assign(:form, adjustment_form())
       |> load_adjustments()}
    else
      nil ->
        {:noreply, put_flash(socket, :error, "Select a member first.")}

      {:error, :invalid_amount} ->
        {:noreply, put_flash(socket, :error, "Amount must be a nonzero whole number.")}

      {:error, :insufficient_balance} ->
        {:noreply, put_flash(socket, :error, "That adjustment would make the balance negative.")}

      {:error, %Ecto.Changeset{} = changeset} ->
        message = DdbmWeb.ChangesetErrors.to_sentence(changeset)

        {:noreply, put_flash(socket, :error, "Could not adjust balance: #{message}.")}
    end
  end

  defp load_adjustments(socket) do
    guild_id = socket.assigns.guild_id

    adjustments =
      Economy.list_admin_adjustments()
      |> Enum.map(fn entry ->
        entry
        |> Map.put(:member_name, Discord.get_display_name(entry.user_id, guild_id))
        |> Map.put(:actor_name, audit_actor_name(entry.actor_id, guild_id))
      end)

    stream(socket, :adjustments, adjustments, reset: true)
  end

  defp adjustment_form(params \\ %{"amount" => "", "note" => ""}) do
    to_form(params, as: :adjustment)
  end

  defp audit_actor_name(nil, _guild_id), do: "Legacy / unknown"

  defp audit_actor_name(actor_id, guild_id),
    do: Discord.get_display_name(actor_id, guild_id) || actor_id

  defp parse_amount(value) when is_binary(value) do
    case Integer.parse(String.trim(value)) do
      {amount, ""} -> amount
      _ -> nil
    end
  end

  defp parse_amount(_value), do: nil

  defp required_amount(value) do
    case parse_amount(value) do
      amount when is_integer(amount) and amount != 0 -> {:ok, amount}
      _ -> {:error, :invalid_amount}
    end
  end

  @impl true
  def render(assigns) do
    ~H"""
    <Layouts.app flash={@flash} current_user={@current_user} current_path={assigns[:current_path]}>
      <.admin_shell
        active={:economy}
        title="Coin Economy"
        subtitle="Adjust member balances with a permanent audit trail"
        icon="🪙"
        max_width="max-w-5xl"
      >
        <section class="card bg-base-100 shadow-sm mb-8">
          <div class="card-body">
            <h2 class="card-title">Adjust a balance</h2>

            <.member_picker
              id="economy-member"
              query={@search_query}
              results={@streams.search_results}
              selected={@selected_member}
              search_event="search_members"
              select_event="select_member"
              clear_event="clear_member"
              search_trigger={:keyup}
              label="Member"
              clear_label="Change"
              clear_id="clear-economy-member"
              show_results={@search_result_count > 0}
              stream_results
            >
              <:selected_detail>
                <div id="selected-member-balance" class="text-sm text-base-content/60">
                  Current balance: {@selected_balance} coins
                </div>
              </:selected_detail>
            </.member_picker>

            <.form
              for={@form}
              id="admin-adjustment-form"
              phx-change="preview"
              phx-submit="adjust"
              class="space-y-4"
            >
              <.input
                field={@form[:amount]}
                type="number"
                label="Signed amount"
                placeholder="100 or -100"
              />
              <.input field={@form[:note]} type="textarea" label="Note (optional)" maxlength="500" />

              <div
                :if={not is_nil(@preview_balance)}
                id="resulting-balance-preview"
                class={[
                  "alert",
                  @preview_balance < 0 && "alert-error",
                  @preview_balance >= 0 && "alert-info"
                ]}
              >
                Resulting balance: {@preview_balance} coins
              </div>

              <button
                id="submit-admin-adjustment"
                type="submit"
                class="btn btn-primary"
                disabled={is_nil(@selected_member)}
              >
                Apply adjustment
              </button>
            </.form>
          </div>
        </section>

        <section class="card bg-base-100 shadow-sm">
          <div class="card-body">
            <h2 class="card-title">Recent adjustments</h2>
            <div id="admin-adjustments" phx-update="stream" class="divide-y divide-base-300">
              <div
                :for={{dom_id, entry} <- @streams.adjustments}
                id={dom_id}
                class="py-3 grid gap-1 sm:grid-cols-4"
              >
                <span class="font-medium">{entry.member_name}</span>
                <span class={(entry.amount > 0 && "text-success") || "text-error"}>
                  {signed(entry.amount)} coins
                </span>
                <span class="text-sm">by {entry.actor_name}</span>
                <span class="text-sm text-base-content/60">{entry.note || "—"}</span>
              </div>
            </div>
          </div>
        </section>
      </.admin_shell>
    </Layouts.app>
    """
  end

  defp signed(amount) when amount > 0, do: "+#{amount}"
  defp signed(amount), do: to_string(amount)
end
