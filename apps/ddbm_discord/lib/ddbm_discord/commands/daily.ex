defmodule DdbmDiscord.Commands.Daily do
  @moduledoc "Handles the /daily command: claim the daily coin allowance."

  alias Ddbm.Economy
  alias Ddbm.Tokens
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  def execute(interaction) do
    user_id = to_string(interaction.member.user_id)

    case Economy.claim_daily(user_id) do
      {:ok, entry} ->
        Helper.reply_ephemeral(
          interaction,
          "✅ Claimed **#{entry.amount}** coins! New balance: **#{Economy.balance(user_id)}**."
        )

      {:error, :already_claimed} ->
        reset_unix =
          Tokens.beginning_of_day()
          |> DateTime.add(24 * 3600, :second)
          |> DateTime.to_unix()

        Helper.reply_ephemeral(
          interaction,
          "⏳ You've already claimed today. Next claim <t:#{reset_unix}:R>."
        )
    end
  end
end
