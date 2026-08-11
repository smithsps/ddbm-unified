defmodule DdbmDiscord.BetInteractions do
  @moduledoc """
  Handles betting message-component (button) and modal-submit interactions.

  Every branch must respond to the interaction (otherwise Discord shows
  "This interaction failed"). Buttons respond with a modal or an ephemeral
  message; modal submits respond ephemerally with success or the specific error.
  The betting user id always comes from the interaction, never the custom id.
  """

  require Logger
  alias Ddbm.{Betting, BettingNotifications, Economy}
  alias DdbmDiscord.Commands.Bet
  alias DdbmDiscord.BetBuilder
  alias DdbmDiscord.MarketMessage
  alias DdbmDiscord.NotificationRole
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  ## Buttons (interaction type 3)

  def handle_button(%{data: %{custom_id: "bet:" <> rest}} = interaction) do
    case String.split(rest, ":") do
      [match_id, side] when side in ["win", "lose"] ->
        user_id = to_string(interaction.member.user_id)
        Economy.ensure_starting_grant(user_id)
        balance = Economy.balance(user_id)

        match = scoped_match(interaction, match_id)

        case match do
          nil ->
            Helper.reply_ephemeral(interaction, Bet.error_message(:not_found))

          match ->
            existing_bet = Betting.get_user_bet(match.id, user_id)

            if existing_bet && existing_bet.side != side do
              Helper.reply_ephemeral(interaction, Bet.error_message(:other_side))
            else
              if Betting.locked?(match) do
                Helper.reply_ephemeral(interaction, Bet.error_message(:locked))
              else
                builder = builder_message(match, side, user_id, 0, balance, existing_bet)

                Helper.reply_ephemeral_components(
                  interaction,
                  builder.content,
                  builder.components
                )
              end
            end
        end

      _ ->
        Helper.reply_ephemeral(interaction, "Unknown button.")
    end
  end

  def handle_button(%{data: %{custom_id: "counter:" <> rest}} = interaction) do
    user_id = to_string(interaction.member.user_id)

    with [match_id, kind_text] <- String.split(rest, ":"),
         kind when kind in [:call, :raise] <- counter_kind(kind_text),
         %{} = match <- scoped_match(interaction, match_id) do
      Economy.ensure_starting_grant(user_id)
      balance = Economy.balance(user_id)
      existing_bet = Betting.get_user_bet(match.id, user_id)

      cond do
        Betting.locked?(match) ->
          Helper.reply_ephemeral(interaction, Bet.error_message(:locked))

        true ->
          case MarketMessage.counterbet(match, kind) do
            :balanced ->
              Helper.reply_ephemeral(
                interaction,
                "The market is balanced now, so there is nothing to Call or Raise."
              )

            {:ok, side, _required} when not is_nil(existing_bet) and existing_bet.side != side ->
              Helper.reply_ephemeral(
                interaction,
                "You already back the leading side. Side-switching isn't allowed; use its normal bet button to top up."
              )

            {:ok, side, required} ->
              estimate = Betting.estimate_payout(match, user_id, side, min(required, balance))

              builder =
                BetBuilder.counter_message(
                  match,
                  side,
                  kind,
                  required,
                  balance,
                  existing_bet,
                  estimate
                )

              Helper.reply_ephemeral_components(interaction, builder.content, builder.components)
          end
      end
    else
      _ -> Helper.reply_ephemeral(interaction, Bet.error_message(:not_found))
    end
  end

  def handle_button(%{data: %{custom_id: "betnotify:" <> rest}} = interaction) do
    user_id = to_string(interaction.member.user_id)

    with [match_id, action] <- String.split(rest, ":"),
         true <- action in ["toggle", "today", "mute"],
         %{} <- scoped_match(interaction, match_id),
         guild_id when not is_nil(guild_id) <- interaction.guild_id do
      handle_notification(interaction, guild_id, user_id, action)
    else
      _ -> Helper.reply_ephemeral(interaction, Bet.error_message(:not_found))
    end
  end

  def handle_button(%{data: %{custom_id: "bb:" <> rest}} = interaction) do
    user_id = to_string(interaction.member.user_id)

    case String.split(rest, ":") do
      [match_id, side, action, total] when side in ["win", "lose"] ->
        handle_builder(interaction, user_id, match_id, side, action, total)

      _ ->
        Helper.update_message(interaction, %{content: "Unknown button.", components: []})
    end
  end

  def handle_button(%{data: %{custom_id: "confirm:" <> match_id}} = interaction) do
    confirmer = to_string(interaction.member.user_id)

    with match when not is_nil(match) <- scoped_match(interaction, match_id) do
      case Betting.confirm_resolution(match, confirmer) do
        {:ok, :resolved, updated} ->
          Helper.reply_ephemeral(
            interaction,
            "🏁 Confirmed — match ##{updated.id} resolved and winners paid out."
          )

        {:error, reason} ->
          Helper.reply_ephemeral(interaction, Bet.error_message(reason))
      end
    else
      _ -> Helper.reply_ephemeral(interaction, "That match doesn't exist.")
    end
  end

  def handle_button(interaction) do
    Helper.reply_ephemeral(interaction, "Unknown button.")
  end

  ## Modal submit (interaction type 5)

  def handle_modal(%{data: %{custom_id: "betmodal:" <> rest}} = interaction) do
    user_id = to_string(interaction.member.user_id)

    with [match_id, side] <- String.split(rest, ":"),
         true <- side in ["win", "lose"],
         match when not is_nil(match) <- scoped_match(interaction, match_id) do
      case parse_amount(extract_amount(interaction)) do
        {:ok, amount} ->
          case Betting.place_bet(match, user_id, side, amount) do
            {:ok, bet} ->
              first_bet? = bet.amount == amount

              estimate =
                match.id
                |> Betting.get_match(interaction.guild_id)
                |> Betting.potential_payout(bet)

              Helper.reply_ephemeral(
                interaction,
                if first_bet? do
                  "✅ Bet **#{amount}** on **#{Betting.side_label(match, side)}** for match ##{match.id}."
                else
                  "✅ Added **#{amount}** on **#{Betting.side_label(match, side)}** — your stake is now **#{bet.amount}**."
                end <>
                  "\nIf #{Betting.side_label(match, side)} hits you'd currently win **#{estimate.winnings}** coins (stake comes back on top). This can grow as coins land on the other side."
              )

            {:error, reason} ->
              Helper.reply_ephemeral(interaction, Bet.error_message(reason))
          end

        :error ->
          Helper.reply_ephemeral(interaction, "Please enter a positive whole number.")
      end
    else
      _ -> Helper.reply_ephemeral(interaction, "That match doesn't exist.")
    end
  end

  def handle_modal(interaction) do
    Helper.reply_ephemeral(interaction, "Unknown form.")
  end

  ## Helpers

  defp extract_amount(interaction) do
    (interaction.data.components || [])
    |> Enum.flat_map(fn row -> row.components || [] end)
    |> Enum.find(fn component -> component.custom_id == MarketMessage.amount_input_id() end)
    |> case do
      %{value: value} -> value
      _ -> nil
    end
  end

  defp handle_builder(interaction, user_id, match_id, side, action, total_text) do
    with {id, ""} <- Integer.parse(match_id),
         {total, ""} <- Integer.parse(total_text),
         true <- total >= 0,
         match when not is_nil(match) <- Betting.get_match(id, interaction.guild_id) do
      Economy.ensure_starting_grant(user_id)
      balance = Economy.balance(user_id)
      existing_bet = Betting.get_user_bet(id, user_id)

      if Betting.locked?(match) do
        Helper.update_message(interaction, %{content: Bet.error_message(:locked), components: []})
      else
        handle_builder_action(
          interaction,
          user_id,
          match,
          side,
          action,
          total,
          balance,
          existing_bet
        )
      end
    else
      nil ->
        Helper.update_message(interaction, %{
          content: Bet.error_message(:not_found),
          components: []
        })

      _ ->
        Helper.update_message(interaction, %{content: "Unknown button.", components: []})
    end
  end

  defp handle_builder_action(
         interaction,
         user_id,
         match,
         side,
         action,
         total,
         balance,
         existing_bet
       )
       when action in ["add10", "add50", "add100", "add250", "add500", "allin", "clear"] do
    new_total = builder_total(action, total, balance)
    builder = builder_message(match, side, user_id, new_total, balance, existing_bet)
    Helper.update_message(interaction, builder)
  end

  defp handle_builder_action(
         interaction,
         _user_id,
         match,
         side,
         "custom",
         _total,
         balance,
         existing_bet
       ) do
    Helper.respond(interaction, MarketMessage.amount_modal(match, side, balance, existing_bet))
  end

  defp handle_builder_action(
         interaction,
         user_id,
         match,
         side,
         "place",
         total,
         _balance,
         _existing_bet
       )
       when total > 0 do
    case Betting.place_bet(match, user_id, side, total) do
      {:ok, bet} ->
        updated_match = Betting.get_match(match.id)
        estimate = Betting.potential_payout(updated_match, bet)

        Helper.update_message(interaction, %{
          content: success_message(updated_match, side, total, bet, estimate),
          components: []
        })

      {:error, reason} when reason in [:locked, :not_found] ->
        Helper.update_message(interaction, %{content: Bet.error_message(reason), components: []})

      {:error, reason} ->
        Helper.update_message(interaction, %{
          content: Bet.error_message(reason),
          components: builder_components(match, side, user_id, total)
        })
    end
  end

  defp handle_builder_action(
         interaction,
         _user_id,
         _match,
         _side,
         _action,
         _total,
         _balance,
         _existing_bet
       ) do
    Helper.update_message(interaction, %{content: "Unknown button.", components: []})
  end

  defp builder_total("allin", _total, balance), do: balance
  defp builder_total("clear", _total, _balance), do: 0

  defp builder_total("add" <> denomination, total, balance) do
    {amount, ""} = Integer.parse(denomination)
    min(total + amount, balance)
  end

  defp builder_message(match, side, user_id, total, balance, existing_bet) do
    estimate = Betting.estimate_payout(match, user_id, side, total)
    BetBuilder.message(match, side, user_id, total, balance, existing_bet, estimate)
  end

  defp builder_components(match, side, user_id, total) do
    balance = Economy.balance(user_id)
    existing_bet = Betting.get_user_bet(match.id, user_id)
    builder_message(match, side, user_id, min(total, balance), balance, existing_bet).components
  end

  defp success_message(match, side, amount, bet, estimate) do
    first_bet? = bet.amount == amount

    if first_bet? do
      "✅ Bet **#{amount}** on **#{Betting.side_label(match, side)}** for match ##{match.id}."
    else
      "✅ Added **#{amount}** on **#{Betting.side_label(match, side)}** — your stake is now **#{bet.amount}**."
    end <>
      "\nIf #{Betting.side_label(match, side)} hits you'd currently win **#{estimate.winnings}** coins (stake comes back on top). This can grow as coins land on the other side."
  end

  defp parse_amount(nil), do: :error

  defp parse_amount(value) when is_binary(value) do
    case Integer.parse(String.trim(value)) do
      {amount, ""} when amount > 0 -> {:ok, amount}
      _ -> :error
    end
  end

  defp scoped_match(%{guild_id: guild_id}, match_id) when not is_nil(guild_id) do
    with {id, ""} <- Integer.parse(match_id) do
      Betting.get_match(id, guild_id)
    else
      _ -> nil
    end
  end

  defp scoped_match(_interaction, _match_id), do: nil

  defp counter_kind("call"), do: :call
  defp counter_kind("raise"), do: :raise
  defp counter_kind(_kind), do: nil

  defp handle_notification(interaction, guild_id, user_id, "today") do
    case BettingNotifications.enable_today(guild_id, user_id) do
      {:ok, subscription} ->
        case NotificationRole.add_betting(guild_id, user_id) do
          :ok ->
            Helper.reply_ephemeral(
              interaction,
              "🔔 Betting alerts are on until <t:#{DateTime.to_unix(subscription.expires_at)}:t>."
            )

          {:error, reason} ->
            Logger.error("Failed to add daily betting role: #{inspect(reason)}")

            Helper.reply_ephemeral(
              interaction,
              "🔔 Your alert preference was saved. Discord role sync will retry shortly."
            )
        end

      {:error, reason} ->
        Logger.error("Failed to save daily betting notification: #{inspect(reason)}")
        Helper.reply_ephemeral(interaction, "Couldn't enable betting alerts right now.")
    end
  end

  defp handle_notification(interaction, guild_id, user_id, "toggle") do
    if BettingNotifications.subscribed?(guild_id, user_id) do
      handle_notification(interaction, guild_id, user_id, "mute")
    else
      handle_notification(interaction, guild_id, user_id, "today")
    end
  end

  defp handle_notification(interaction, guild_id, user_id, "mute") do
    case NotificationRole.remove_betting(guild_id, user_id) do
      :ok ->
        {:ok, _existed?} = BettingNotifications.mute(guild_id, user_id)
        Helper.reply_ephemeral(interaction, "🔕 Betting alerts are muted.")

      {:error, :role_not_found} ->
        # The desired state can still be persisted when the configured role was removed.
        {:ok, _existed?} = BettingNotifications.mute(guild_id, user_id)
        Helper.reply_ephemeral(interaction, "🔕 Betting alerts are muted.")

      {:error, reason} ->
        Logger.error("Failed to remove daily betting role: #{inspect(reason)}")
        Helper.reply_ephemeral(interaction, "Couldn't mute alerts yet. Please try again.")
    end
  end
end
