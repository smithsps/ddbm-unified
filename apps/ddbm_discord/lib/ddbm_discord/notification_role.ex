defmodule DdbmDiscord.NotificationRole do
  @moduledoc "Manages the configured bot-notification role for slash commands."

  alias DdbmDiscord.DiscordApi
  alias Nostrum.Cache.GuildCache

  @role_name "bot-notify"

  @doc "Adds the bot-notification role to a guild member."
  def add(guild_id, user_id), do: update(:add, guild_id, user_id)

  @doc "Removes the bot-notification role from a guild member."
  def remove(guild_id, user_id), do: update(:remove, guild_id, user_id)

  defp update(action, guild_id, user_id) do
    with {:ok, role_id} <- role_id(guild_id),
         {:ok} <- apply_role(action, guild_id, user_id, role_id) do
      :ok
    end
  end

  defp role_id(guild_id) do
    with {:ok, guild} <- GuildCache.get(guild_id),
         {_id, role} <- Enum.find(guild.roles, fn {_id, role} -> role.name == @role_name end) do
      {:ok, role.id}
    else
      nil -> {:error, :role_not_found}
      {:error, reason} -> {:error, reason}
    end
  end

  defp apply_role(:add, guild_id, user_id, role_id),
    do: normalize(DiscordApi.add_member_role(guild_id, user_id, role_id))

  defp apply_role(:remove, guild_id, user_id, role_id),
    do: normalize(DiscordApi.remove_member_role(guild_id, user_id, role_id))

  defp normalize({:ok}), do: {:ok}
  defp normalize({:ok, _value}), do: {:ok}
  defp normalize({:error, reason}), do: {:error, reason}
end
