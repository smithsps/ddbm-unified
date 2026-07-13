defmodule DdbmDiscord.Commands.Unregister do
  @moduledoc """
  Handles the /unregister command to unsubscribe users from bot notifications.
  """

  require Logger

  alias DdbmDiscord.Helpers.Interaction, as: Helper

  @bot_notify_role "bot-notify"

  def execute(interaction) do
    guild_id = interaction.guild_id
    user_id = interaction.member.user_id

    with {:ok, role} <- find_role(guild_id),
         :ok <- remove_role(guild_id, user_id, role.id) do
      Helper.reply_ephemeral(interaction, "You have been removed from notifications and #bot-commands.")
    else
      {:error, :role_not_found} ->
        Logger.error("Role '#{@bot_notify_role}' not found in guild #{guild_id}")
        Helper.reply_ephemeral(interaction, "There was an unexpected error, you were not unregistered.")

      {:error, reason} ->
        Logger.error("Failed to unregister user #{user_id}: #{inspect(reason)}")
        Helper.reply_ephemeral(interaction, "There was an unexpected error, you were not unregistered.")
    end
  end

  defp find_role(guild_id) do
    case Nostrum.Cache.GuildCache.get(guild_id) do
      {:ok, guild} ->
        role = Enum.find(guild.roles, fn {_id, role} -> role.name == @bot_notify_role end)

        case role do
          {_id, role} -> {:ok, role}
          nil -> {:error, :role_not_found}
        end

      {:error, reason} ->
        {:error, reason}
    end
  end

  defp remove_role(guild_id, user_id, role_id) do
    case DdbmDiscord.DiscordApi.remove_member_role(guild_id, user_id, role_id) do
      {:ok} -> :ok
      {:error, reason} -> {:error, reason}
    end
  end
end
