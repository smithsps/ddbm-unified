defmodule DdbmDiscord.BetBuilder do
  @moduledoc "Builds the ephemeral, stateless bet-builder message."

  alias Ddbm.Betting
  alias Ddbm.Betting.Match
  alias Nostrum.Struct.Component.{ActionRow, Button}
  alias Nostrum.Constants.ButtonStyle

  @denominations [10, 50, 100, 250, 500]

  @doc "Returns the content and components for a bet builder."
  def message(%Match{} = match, side, _user_id, total, balance, existing_bet, estimate) do
    side_label = Betting.side_label(match, side)
    total = max(total, 0)

    existing_line =
      case existing_bet do
        nil -> nil
        bet -> "You have #{bet.amount} on #{side_label} — this adds to it."
      end

    content =
      [
        "Betting on **#{side_label}** • Match ##{match.id}",
        "Adding: **#{total}** 🪙 • Balance: #{balance}",
        existing_line,
        "If #{side_label} hits you'd currently win **~#{estimate.winnings}** coins."
      ]
      |> Enum.reject(&is_nil/1)
      |> Enum.join("\n")

    %{
      content: content,
      components: components(match, side, total, balance)
    }
  end

  defp components(match, side, total, balance) do
    denominations =
      Enum.map(@denominations, fn denomination ->
        Button.interaction_button(
          "+#{denomination}",
          custom_id(match.id, side, "add#{denomination}", total),
          style: ButtonStyle.secondary(),
          disabled: total + denomination > balance
        )
      end)

    controls = [
      Button.interaction_button("🎰 All in", custom_id(match.id, side, "allin", total),
        style: ButtonStyle.success()
      ),
      Button.interaction_button("↺ Clear", custom_id(match.id, side, "clear", total),
        style: ButtonStyle.secondary()
      ),
      Button.interaction_button("Custom…", "bb:#{match.id}:#{side}:custom:#{total}",
        style: ButtonStyle.primary()
      ),
      Button.interaction_button("✅ Place bet", custom_id(match.id, side, "place", total),
        style: ButtonStyle.success(),
        disabled: total == 0
      )
    ]

    [ActionRow.action_row(denominations), ActionRow.action_row(controls)]
  end

  defp custom_id(match_id, side, action, total), do: "bb:#{match_id}:#{side}:#{action}:#{total}"
end
