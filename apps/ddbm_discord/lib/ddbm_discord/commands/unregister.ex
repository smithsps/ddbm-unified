defmodule DdbmDiscord.Commands.Unregister do
  @moduledoc """
  Handles the /unregister command to unsubscribe users from bot notifications.
  """

  require Logger

  alias DdbmDiscord.Helpers.Interaction, as: Helper
  alias DdbmDiscord.NotificationRole

  @bot_notify_role "bot-notify"

  def execute(interaction) do
    guild_id = interaction.guild_id
    user_id = interaction.member.user_id

    case NotificationRole.remove(guild_id, user_id) do
      :ok ->
        Helper.reply_ephemeral(
          interaction,
          "You have been removed from notifications and #bot-commands."
        )

      {:error, :role_not_found} ->
        Logger.error("Role '#{@bot_notify_role}' not found in guild #{guild_id}")

        Helper.reply_ephemeral(
          interaction,
          "There was an unexpected error, you were not unregistered."
        )

      {:error, reason} ->
        Logger.error("Failed to unregister user #{user_id}: #{inspect(reason)}")

        Helper.reply_ephemeral(
          interaction,
          "There was an unexpected error, you were not unregistered."
        )
    end
  end
end
