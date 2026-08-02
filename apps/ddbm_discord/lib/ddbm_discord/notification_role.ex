defmodule DdbmDiscord.NotificationRole do
  @moduledoc "Manages the configured bot-notification role for slash commands."

  alias DdbmDiscord.DiscordApi
  alias Nostrum.Cache.GuildCache

  @role_name "bot-notify"
  @betting_role_name "bet-notify-today"

  @doc "Adds the bot-notification role to a guild member."
  def add(guild_id, user_id), do: update(:add, guild_id, user_id)

  @doc "Removes the bot-notification role from a guild member."
  def remove(guild_id, user_id), do: update(:remove, guild_id, user_id)

  @doc "Adds the reusable daily betting-notification role."
  def add_betting(guild_id, user_id),
    do: update_named(:add, guild_id, user_id, @betting_role_name)

  @doc "Removes the reusable daily betting-notification role."
  def remove_betting(guild_id, user_id),
    do: update_named(:remove, guild_id, user_id, @betting_role_name)

  @doc "Returns the configured daily betting role id using Discord's authoritative role list."
  def betting_role_id(guild_id), do: rest_role_id(guild_id, @betting_role_name)

  defp update(action, guild_id, user_id) do
    with {:ok, role_id} <- role_id(guild_id),
         {:ok} <- apply_role(action, guild_id, user_id, role_id) do
      :ok
    end
  end

  defp update_named(action, guild_id, user_id, role_name) do
    with {:ok, role_id} <- rest_role_id(guild_id, role_name),
         {:ok} <- apply_role(action, guild_id, user_id, role_id) do
      :ok
    end
  end

  defp rest_role_id(guild_id, role_name) do
    with {:ok, roles} <- DiscordApi.guild_roles(guild_id),
         %{} = role <- Enum.find(roles, &(Map.get(&1, :name) == role_name)) do
      {:ok, Map.fetch!(role, :id)}
    else
      nil -> {:error, :role_not_found}
      {:error, reason} -> {:error, reason}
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
    do:
      normalize(
        DiscordApi.add_member_role(snowflake(guild_id), snowflake(user_id), snowflake(role_id))
      )

  defp apply_role(:remove, guild_id, user_id, role_id),
    do:
      normalize(
        DiscordApi.remove_member_role(snowflake(guild_id), snowflake(user_id), snowflake(role_id))
      )

  defp snowflake(value) when is_integer(value), do: value
  defp snowflake(value) when is_binary(value), do: String.to_integer(value)

  defp normalize({:ok}), do: {:ok}
  defp normalize({:ok, _value}), do: {:ok}
  defp normalize({:error, reason}), do: {:error, reason}
end
