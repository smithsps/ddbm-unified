defmodule DdbmWeb.TokenComponents do
  @moduledoc """
  Reusable components for token display and interaction.
  """

  use Phoenix.Component

  alias Ddbm.Tokens.Token

  @doc """
  Displays a transaction row.

  ## Examples

      <.transaction_row transaction={@transaction} current_user_id={@current_user.discord_id} />

  """
  attr :transaction, :map, required: true
  attr :current_user_id, :string, default: nil
  attr :class, :string, default: ""
  attr :id, :string, default: nil

  def transaction_row(assigns) do
    token_def = Token.get(assigns.transaction.token)
    guild_id = Application.get_env(:ddbm_discord, :guild_id)

    sender_name = Ddbm.Discord.display_name(assigns.transaction.sender_user_id, guild_id)
    receiver_name = Ddbm.Discord.display_name(assigns.transaction.user_id, guild_id)
    sender_avatar = Ddbm.Discord.get_avatar(assigns.transaction.sender_user_id, guild_id)
    receiver_avatar = Ddbm.Discord.get_avatar(assigns.transaction.user_id, guild_id)

    is_received = assigns.transaction.user_id == assigns.current_user_id
    is_sent = assigns.transaction.sender_user_id == assigns.current_user_id
    is_third_party = !is_received && !is_sent

    assigns =
      assigns
      |> assign(:token_def, token_def)
      |> assign(:token_name, Token.display_name(token_def, assigns.transaction.amount))
      |> assign(:is_received, is_received)
      |> assign(:is_sent, is_sent)
      |> assign(:is_third_party, is_third_party)
      |> assign(:sender_name, sender_name)
      |> assign(:receiver_name, receiver_name)
      |> assign(:sender_avatar, sender_avatar)
      |> assign(:receiver_avatar, receiver_avatar)

    ~H"""
    <div
      id={@id}
      class={[
        "flex items-center justify-between p-4 rounded-lg",
        "bg-base-100 hover:bg-base-300/50 transition-colors shadow-sm",
        @class
      ]}
    >
      <div class="flex items-center gap-4">
        <div class="text-2xl">{@token_def.icon}</div>
        <div>
          <div class="font-medium flex items-center gap-2 flex-wrap">
            <%= cond do %>
              <% @is_received -> %>
                <span class="inline-flex items-center gap-1.5">
                  <%= if @sender_avatar do %>
                    <img
                      src={@sender_avatar}
                      alt={@sender_name}
                      class="w-5 h-5 rounded-full ring-1 ring-primary/30"
                    />
                  <% end %>
                  <span class="text-primary">{@sender_name}</span>
                </span>
                gave you
                <%= if @transaction.amount == 1 do %>
                  a <span class="text-success">{@token_name}</span>
                <% else %>
                  <span class="text-success">{@transaction.amount} {@token_name}</span>
                <% end %>
              <% @is_sent -> %>
                You gave
                <%= if @transaction.amount == 1 do %>
                  a <span class="text-accent">{@token_name}</span>
                <% else %>
                  <span class="text-accent">{@transaction.amount} {@token_name}</span>
                <% end %>
                to
                <span class="inline-flex items-center gap-1.5">
                  <%= if @receiver_avatar do %>
                    <img
                      src={@receiver_avatar}
                      alt={@receiver_name}
                      class="w-5 h-5 rounded-full ring-1 ring-primary/30"
                    />
                  <% end %>
                  <span class="text-primary">{@receiver_name}</span>
                </span>
              <% @is_third_party -> %>
                <span class="inline-flex items-center gap-1.5">
                  <%= if @sender_avatar do %>
                    <img
                      src={@sender_avatar}
                      alt={@sender_name}
                      class="w-5 h-5 rounded-full ring-1 ring-primary/30"
                    />
                  <% end %>
                  <span class="text-primary">{@sender_name}</span>
                </span>
                gave
                <%= if @transaction.amount == 1 do %>
                  a <span class="text-base-content/80">{@token_name}</span>
                <% else %>
                  <span class="text-base-content/80">{@transaction.amount} {@token_name}</span>
                <% end %>
                to
                <span class="inline-flex items-center gap-1.5">
                  <%= if @receiver_avatar do %>
                    <img
                      src={@receiver_avatar}
                      alt={@receiver_name}
                      class="w-5 h-5 rounded-full ring-1 ring-primary/30"
                    />
                  <% end %>
                  <span class="text-primary">{@receiver_name}</span>
                </span>
            <% end %>
          </div>
          <div class="text-sm text-base-content/60">
            {DdbmWeb.CoreComponents.format_datetime(@transaction.inserted_at)}
          </div>
        </div>
      </div>
    </div>
    """
  end

  @doc """
  Displays a user avatar with Discord profile picture.

  ## Examples

      <.user_avatar user={@user} size="sm" />
      <.user_avatar user={@user} size="lg" />

  """
  attr :user, :map, required: true
  attr :size, :string, default: "md"
  attr :class, :string, default: ""

  def user_avatar(assigns) do
    size_classes =
      case assigns.size do
        "sm" -> "w-8 h-8"
        "md" -> "w-12 h-12"
        "lg" -> "w-16 h-16"
        "xl" -> "w-24 h-24"
        _ -> "w-12 h-12"
      end

    assigns = assign(assigns, :size_classes, size_classes)

    ~H"""
    <%= if @user.discord_avatar do %>
      <img
        src={@user.discord_avatar}
        alt={@user.discord_username}
        class={[@size_classes, "rounded-full ring-2 ring-primary/30", @class]}
      />
    <% else %>
      <div class={[
        @size_classes,
        "rounded-full ring-2 ring-primary/30 bg-primary",
        "flex items-center justify-center text-primary-content font-bold",
        @class
      ]}>
        {String.first(@user.discord_username || "?")}
      </div>
    <% end %>
    """
  end

  @doc """
  Displays a token balance card.

  ## Examples

      <.token_balance_card token="carry" balance={5} />

  """
  attr :token, :string, required: true
  attr :balance, :integer, required: true
  attr :class, :string, default: ""

  def token_balance_card(assigns) do
    token_def = Token.get(assigns.token)
    assigns = assign(assigns, :token_def, token_def)

    ~H"""
    <div class={[
      "p-4 rounded-xl bg-base-100 shadow-sm",
      "hover:shadow-lg transition-all",
      @class
    ]}>
      <div
        class="tooltip tooltip-bottom flex items-center justify-between px-2"
        data-tip={[@token_def.name]}
      >
        <span class="text-4xl">{@token_def.icon}</span>
        <span class="text-3xl font-bold text-base-content">{@balance}</span>
      </div>
    </div>
    """
  end

  attr :id, :string, required: true
  attr :entries, :list, required: true
  attr :current_user_id, :string, default: nil

  slot :col, required: true do
    attr :label, :string, required: true
  end

  def leaderboard_table(assigns) do
    ~H"""
    <div id={@id} class="overflow-hidden rounded-lg bg-base-100 shadow-sm">
      <table class="w-full">
        <thead class="bg-base-300/30">
          <tr>
            <th class="px-6 py-3 text-left">Rank</th>
            <th class="px-6 py-3 text-left">User</th>
            <th :for={col <- @col} class="px-6 py-3 text-right">{col.label}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-base-300/30">
          <tr
            :for={{entry, rank} <- Enum.with_index(@entries, 1)}
            class={["hover:bg-base-200", entry.user_id == @current_user_id && "bg-base-200"]}
          >
            <td class="px-6 py-4">
              {if rank <= 3, do: Enum.at(["🥇", "🥈", "🥉"], rank - 1), else: rank}
            </td>
            <td class="px-6 py-4">
              <div class="flex items-center gap-3">
                <img
                  :if={entry.avatar_url}
                  src={entry.avatar_url}
                  alt={entry.display_name}
                  class="size-8 rounded-full"
                />
                <span
                  :if={!entry.avatar_url}
                  class="size-8 rounded-full bg-primary text-primary-content flex items-center justify-center"
                >
                  {String.first(entry.display_name)}
                </span>
                <span class={[
                  "font-medium",
                  entry.user_id == @current_user_id && "text-primary"
                ]}>
                  {entry.display_name}<span
                    :if={entry.user_id == @current_user_id}
                    class="ml-2 text-xs"
                  >(You)</span>
                </span>
              </div>
            </td>
            <td :for={col <- @col} class="px-6 py-4 text-right">{render_slot(col, entry)}</td>
          </tr>
        </tbody>
      </table>
    </div>
    """
  end

  @doc """
  Displays a rate limit indicator.

  ## Examples

      <.rate_limit_indicator token="carry" used={2} limit={3} />

  """
  attr :token, :string, required: true
  attr :used, :integer, required: true
  attr :limit, :integer, required: true
  attr :period, :string, default: "daily"
  attr :class, :string, default: ""

  def rate_limit_indicator(assigns) do
    token_def = Token.get(assigns.token)
    percentage = if assigns.limit > 0, do: assigns.used / assigns.limit * 100, else: 0
    remaining = max(assigns.limit - assigns.used, 0)

    assigns =
      assigns
      |> assign(:token_def, token_def)
      |> assign(:percentage, percentage)
      |> assign(:remaining, remaining)

    ~H"""
    <div class={["space-y-2", @class]}>
      <div class="flex items-center justify-between text-sm">
        <span class="text-base-content/60">
          {@token_def.icon} {@period} limit
        </span>
        <span class={[
          "font-medium",
          @remaining > 0 && "text-success",
          @remaining == 0 && "text-error"
        ]}>
          {@used}/{@limit}
        </span>
      </div>
      <div class="h-2 bg-base-300/50 rounded-full overflow-hidden">
        <div
          class={[
            "h-full transition-all duration-300",
            @percentage < 75 && "bg-success",
            @percentage >= 75 && @percentage < 100 && "bg-warning",
            @percentage >= 100 && "bg-error"
          ]}
          style={"width: #{min(@percentage, 100)}%"}
        >
        </div>
      </div>
      <%= if @remaining > 0 do %>
        <p class="text-xs text-base-content/50">{@remaining} remaining {@period}</p>
      <% else %>
        <p class="text-xs text-error">Limit reached for {@period}</p>
      <% end %>
    </div>
    """
  end
end
