defmodule DdbmDiscord.Commands.Balance do
  @moduledoc "Handles the /balance command: coin balance + remaining bet allowance."

  alias Ddbm.{Economy, Betting}
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  def execute(interaction) do
    user_id = to_string(interaction.member.user_id)
    Economy.ensure_starting_grant(user_id)

    balance = Economy.balance(user_id)
    remaining = Betting.remaining_daily_allowance(user_id)

    Helper.reply_ephemeral(
      interaction,
      "💰 Balance: **#{balance}** coins\n🎲 Remaining bet allowance today: **#{remaining}** coins"
    )
  end
end
