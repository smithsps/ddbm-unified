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
  alias DdbmDiscord.MatchEmbed
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  ## Buttons (interaction type 3)

  def handle_button(%{data: %{custom_id: "bet:" <> rest}} = interaction) do
    case String.split(rest, ":") do
      [match_id, side] when side in ["win", "lose"] ->
        # Respond with the amount modal (type 9).
        user_id = to_string(interaction.member.user_id)
        Economy.ensure_starting_grant(user_id)
        balance = Economy.balance(user_id)

        label =
          case Integer.parse(match_id) do
            {id, ""} -> Betting.get_match(id) |> then(&(&1 && Betting.side_label(&1, side)))
            _ -> nil
          end

        Helper.respond(interaction, MatchEmbed.amount_modal(match_id, side, balance, label))

      _ ->
        Helper.reply_ephemeral(interaction, "Unknown button.")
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
              estimate =
                id
                |> Betting.get_match()
                |> Betting.potential_payout(bet)

              Helper.reply_ephemeral(
                interaction,
                "✅ Bet **#{amount}** on **#{Betting.side_label(match, side)}** for match ##{match.id}.\n" <>
                  "If it wins you'd currently get **#{estimate.total}** back " <>
                  "(#{estimate.winnings} winnings). This can grow as coins land on the other side."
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

  defp parse_amount(nil), do: :error

  defp parse_amount(value) when is_binary(value) do
    case Integer.parse(String.trim(value)) do
      {amount, ""} when amount > 0 -> {:ok, amount}
      _ -> :error
    end
  end
end
