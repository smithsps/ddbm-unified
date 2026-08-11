defmodule DdbmDiscord.MatchBoard do
  @moduledoc """
  Single GenServer that owns the Discord embed for every match. It subscribes to
  `Ddbm.Betting` change notifications and, processing its mailbox sequentially,
  serializes all message create/edit calls so concurrent changes can't clobber
  each other.

  On each `{:match_changed, id, _guild}` it reloads the match: if no
  `discord_message_id` is stored yet it posts the embed and stores the id,
  otherwise it edits the existing message. This unifies the create/edit path so
  matches opened from the web also get an embed. On resolution it also posts a
  one-time results message pinging winners.

  All betting traffic (embeds, results, `{:betting_notice, ...}` texts) goes to
  the dedicated betting channel (`:betting_channel_id`), falling back to the
  general bot channel when none is configured.
  """

  use GenServer
  require Logger

  alias Ddbm.{Betting, BettingNotifications}
  alias DdbmDiscord.{DiscordApi, MarketMessage, MessageUpsert, NotificationRole}

  @reconcile_interval :timer.minutes(1)

  def start_link(opts) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    Betting.subscribe()
    guild_id = Application.get_env(:ddbm_discord, :guild_id)
    send(self(), :reconcile)

    {:ok,
     %{
       guild_id: guild_id && to_string(guild_id),
       guild_snowflake: guild_id,
       reconcile_interval:
         Application.get_env(:ddbm_discord, :match_board_reconcile_interval, @reconcile_interval)
     }}
  end

  @impl true
  def handle_info({:match_changed, match_id, guild_id}, state) do
    state =
      if handles_guild?(state, guild_id) do
        case Betting.get_match(match_id, guild_id) do
          nil -> state
          match -> render(match, state)
        end
      else
        state
      end

    {:noreply, state}
  rescue
    error ->
      Logger.error("MatchBoard: match #{match_id} render failed: #{Exception.message(error)}")
      {:noreply, state}
  end

  @impl true
  def handle_info({:betting_notice, guild_id, text}, state) do
    if handles_guild?(state, guild_id) do
      case betting_channel_id() do
        nil ->
          :ok

        channel_id ->
          case DiscordApi.create_message(channel_id, content: text) do
            {:ok, _} ->
              :ok

            {:error, error} ->
              Logger.error("MatchBoard: failed to post notice: #{inspect(error)}")
          end
      end
    end

    {:noreply, state}
  end

  def handle_info(:reconcile, state) do
    state = reconcile(state)
    Process.send_after(self(), :reconcile, state.reconcile_interval)
    {:noreply, state}
  end

  def handle_info(_msg, state), do: {:noreply, state}

  ## Internal

  defp betting_channel_id do
    Application.get_env(:ddbm_discord, :betting_channel_id) ||
      Application.get_env(:ddbm_discord, :bot_channel_id)
  end

  defp render(match, state) do
    channel_id = betting_channel_id()

    cond do
      is_nil(channel_id) ->
        state

      settled_without_bets?(match) ->
        # Nobody bet: a resolved/canceled market is pure noise, so the embed is
        # removed and no results message is posted.
        remove_message(channel_id, match)
        state

      true ->
        upsert_message(channel_id, match)
        maybe_announce_result(channel_id, match)
        state
    end
  end

  defp settled_without_bets?(%{state: match_state, bets: bets})
       when match_state in ["resolved", "canceled"],
       do: (bets || []) == []

  defp settled_without_bets?(_match), do: false

  defp remove_message(_channel_id, %{discord_message_id: nil}), do: :ok

  defp remove_message(channel_id, match) do
    case DiscordApi.delete_message(channel_id, String.to_integer(match.discord_message_id)) do
      {:error, error} ->
        Logger.error(
          "MatchBoard: failed to delete embed for match #{match.id}: #{inspect(error)}"
        )

      _ok ->
        Betting.set_discord_message(match, %{discord_message_id: nil})
    end
  end

  defp upsert_message(channel_id, match) do
    mention = if match.discord_message_id, do: nil, else: notification_mention(match)
    options = MarketMessage.message_options(match, mention)

    options =
      if match.discord_message_id do
        Keyword.merge(options, content: nil, embeds: [])
      else
        options
      end

    case MessageUpsert.upsert(channel_id, match.discord_message_id, options) do
      {:created, message} ->
        case Betting.set_discord_message(match, %{discord_message_id: to_string(message.id)}) do
          {:ok, _match} ->
            :ok

          {:error, error} ->
            Logger.error("MatchBoard: failed to persist embed id: #{inspect(error)}")
        end

      {:updated, _message} ->
        :ok

      {:error, error} ->
        action = if match.discord_message_id, do: "edit", else: "post"

        Logger.error(
          "MatchBoard: failed to #{action} embed for match #{match.id}: #{inspect(error)}"
        )
    end
  end

  defp maybe_announce_result(
         channel_id,
         %{state: "resolved", discord_result_message_id: nil} = match
       ) do
    case DiscordApi.create_message(channel_id, content: results_message(match)) do
      {:ok, message} ->
        case Betting.set_discord_message(match, %{
               discord_result_message_id: to_string(message.id)
             }) do
          {:ok, _match} ->
            :ok

          {:error, error} ->
            Logger.error("MatchBoard: failed to persist result id: #{inspect(error)}")
        end

      {:error, error} ->
        Logger.error(
          "MatchBoard: failed to announce result for match #{match.id}: #{inspect(error)}"
        )
    end
  end

  defp maybe_announce_result(_channel_id, _match), do: :ok

  defp reconcile(%{guild_id: nil} = state), do: state

  defp reconcile(state) do
    active_matches = Betting.list_active_matches(state.guild_id)
    pending_results = BettingNotifications.list_pending_result_matches(state.guild_id)

    Enum.each(active_matches ++ pending_results, &render(&1, state))
    reconcile_notification_roles(state)
    state
  rescue
    error ->
      Logger.error("MatchBoard: reconciliation failed: #{Exception.message(error)}")
      state
  end

  defp reconcile_notification_roles(state) do
    now = DateTime.utc_now()

    Enum.each(BettingNotifications.list_expired(state.guild_id, now), fn subscription ->
      case NotificationRole.remove_betting(state.guild_snowflake, subscription.user_id) do
        :ok ->
          BettingNotifications.delete(subscription)

        {:error, :role_not_found} ->
          BettingNotifications.delete(subscription)

        {:error, error} ->
          Logger.error(
            "MatchBoard: failed to remove expired betting role from #{subscription.user_id}: #{inspect(error)}"
          )
      end
    end)

    Enum.each(BettingNotifications.list_active(state.guild_id, now), fn subscription ->
      case NotificationRole.add_betting(state.guild_snowflake, subscription.user_id) do
        :ok ->
          :ok

        {:error, error} ->
          Logger.error(
            "MatchBoard: failed to reconcile betting role for #{subscription.user_id}: #{inspect(error)}"
          )
      end
    end)
  end

  # The mention line is only included on initial creation (edits pass mention: nil
  # and empty allowed_mentions), so Discord never re-notifies on later edits.
  defp notification_mention(%{discord_message_id: nil, state: "open"} = match) do
    if DateTime.diff(match.locks_at, DateTime.utc_now(), :second) >= 60 and
         BettingNotifications.active?(match.guild_id) do
      case NotificationRole.betting_role_id(snowflake(match.guild_id)) do
        {:ok, role_id} ->
          "<@&#{role_id}> A new betting market is open."

        {:error, error} ->
          Logger.error("MatchBoard: betting notification role unavailable: #{inspect(error)}")
          nil
      end
    end
  end

  defp notification_mention(_match), do: nil

  defp handles_guild?(%{guild_id: nil}, _guild_id), do: true
  defp handles_guild?(state, guild_id), do: state.guild_id == to_string(guild_id)

  defp snowflake(value) when is_integer(value), do: value
  defp snowflake(value) when is_binary(value), do: String.to_integer(value)

  # Reads the *stored* resolution results (bet status/payout written by the
  # payout transaction) rather than recomputing: with overflow pools a
  # recomputation after the fact would use the post-payout pool balance and
  # drift from what was actually paid.
  defp results_message(match) do
    winners = Enum.filter(match.bets || [], &(&1.status == "won"))

    header = "🏁 **#{match.title}** resolved: **#{Betting.side_label(match, match.outcome)}**"

    if winners == [] do
      "#{header}\nNo winners this time."
    else
      lines =
        Enum.map(winners, fn bet ->
          winnings = bet.payout || 0
          "<@#{bet.user_id}> won #{winnings} coins"
        end)

      "#{header}\n" <> Enum.join(lines, "\n")
    end
  end
end
