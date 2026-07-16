defmodule DdbmDiscord.Commands.Register do
  @moduledoc """
  Handles the /register command to subscribe users to bot notifications.
  """

  require Logger

  alias DdbmDiscord.Helpers.Interaction, as: Helper
  alias DdbmDiscord.NotificationRole

  @bot_notify_role "bot-notify"

  def execute(interaction) do
    guild_id = interaction.guild_id
    user_id = interaction.member.user_id

    case NotificationRole.add(guild_id, user_id) do
      :ok ->
        Helper.reply_ephemeral(interaction, "You will now get notifications from #bot-commands.")

      {:error, :role_not_found} ->
        Logger.error("Role '#{@bot_notify_role}' not found in guild #{guild_id}")

        Helper.reply_ephemeral(
          interaction,
          "There was an unexpected error, you were not registered."
        )

      {:error, reason} ->
        Logger.error("Failed to register user #{user_id}: #{inspect(reason)}")

        Helper.reply_ephemeral(
          interaction,
          "There was an unexpected error, you were not registered."
        )
    end
  end
end
