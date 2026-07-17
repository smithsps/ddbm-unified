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

  alias Ddbm.Betting
  alias DdbmDiscord.{DiscordApi, MatchEmbed, MessageUpsert}

  def start_link(opts) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    Betting.subscribe()
    {:ok, %{announced: MapSet.new()}}
  end

  @impl true
  def handle_info({:match_changed, match_id, _guild_id}, state) do
    state =
      case Betting.get_match(match_id) do
        nil -> state
        match -> render(match, state)
      end

    {:noreply, state}
  end

  @impl true
  def handle_info({:betting_notice, _guild_id, text}, state) do
    case betting_channel_id() do
      nil ->
        :ok

      channel_id ->
        case DiscordApi.create_message(channel_id, content: text) do
          {:ok, _} -> :ok
          {:error, error} -> Logger.error("MatchBoard: failed to post notice: #{inspect(error)}")
        end
    end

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
        maybe_announce_result(channel_id, match, state)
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
    embed = MatchEmbed.embed(match)
    components = MatchEmbed.components(match)

    case MessageUpsert.upsert(channel_id, match.discord_message_id,
           embeds: [embed],
           components: components
         ) do
      {:created, message} ->
        Betting.set_discord_message(match, %{discord_message_id: to_string(message.id)})

      {:updated, _message} ->
        :ok

      {:error, error} ->
        action = if match.discord_message_id, do: "edit", else: "post"

        Logger.error(
          "MatchBoard: failed to #{action} embed for match #{match.id}: #{inspect(error)}"
        )
    end
  end

  defp maybe_announce_result(channel_id, %{state: "resolved"} = match, state) do
    if MapSet.member?(state.announced, match.id) do
      state
    else
      DiscordApi.create_message(channel_id, content: results_message(match))
      %{state | announced: MapSet.put(state.announced, match.id)}
    end
  end

  defp maybe_announce_result(_channel_id, _match, state), do: state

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
          "<@#{bet.user_id}> +#{bet.amount + winnings} coins (stake #{bet.amount} + #{winnings})"
        end)

      "#{header}\n" <> Enum.join(lines, "\n")
    end
  end
end
