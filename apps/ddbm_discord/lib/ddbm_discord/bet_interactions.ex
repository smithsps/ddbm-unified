defmodule DdbmDiscord.BetInteractions do
  @moduledoc """
  Handles betting message-component (button) and modal-submit interactions.

  Every branch must respond to the interaction (otherwise Discord shows
  "This interaction failed"). Buttons respond with a modal or an ephemeral
  message; modal submits respond ephemerally with success or the specific error.
  The betting user id always comes from the interaction, never the custom id.
  """

  require Logger
  alias Ddbm.{Betting, Economy}
  alias DdbmDiscord.Commands.Bet
  alias DdbmDiscord.BetBuilder
  alias DdbmDiscord.MatchEmbed
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  ## Buttons (interaction type 3)

  def handle_button(%{data: %{custom_id: "bet:" <> rest}} = interaction) do
    case String.split(rest, ":") do
      [match_id, side] when side in ["win", "lose"] ->
        user_id = to_string(interaction.member.user_id)
        Economy.ensure_starting_grant(user_id)
        balance = Economy.balance(user_id)

        match =
          case Integer.parse(match_id) do
            {id, ""} -> Betting.get_match(id)
            _ -> nil
          end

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

    with {id, ""} <- Integer.parse(match_id),
         match when not is_nil(match) <- Betting.get_match(id) do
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
         {id, ""} <- Integer.parse(match_id),
         match when not is_nil(match) <- Betting.get_match(id) do
      case parse_amount(extract_amount(interaction)) do
        {:ok, amount} ->
          case Betting.place_bet(match, user_id, side, amount) do
            {:ok, bet} ->
              first_bet? = bet.amount == amount

              estimate =
                id
                |> Betting.get_match()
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
    |> Enum.find(fn component -> component.custom_id == MatchEmbed.amount_input_id() end)
    |> case do
      %{value: value} -> value
      _ -> nil
    end
  end

  defp handle_builder(interaction, user_id, match_id, side, action, total_text) do
    with {id, ""} <- Integer.parse(match_id),
         {total, ""} <- Integer.parse(total_text),
         true <- total >= 0,
         match when not is_nil(match) <- Betting.get_match(id) do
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
    Helper.respond(interaction, MatchEmbed.amount_modal(match, side, balance, existing_bet))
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
end
