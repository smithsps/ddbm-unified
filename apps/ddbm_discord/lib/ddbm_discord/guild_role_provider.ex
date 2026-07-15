defmodule DdbmDiscord.GuildRoleProvider do
  @moduledoc "Loads assignable roles from Discord for the role-menu admin UI."

  @behaviour Ddbm.RoleMenus.RoleProvider

  alias DdbmDiscord.DiscordApi

  @impl true
  def list_roles(guild_id) do
    with {:ok, snowflake} <- snowflake(guild_id),
         {:ok, roles} <- DiscordApi.guild_roles(snowflake) do
      roles =
        roles
        |> Enum.reject(&(&1.managed == true or to_string(&1.id) == to_string(guild_id)))
        |> Enum.sort_by(&(&1.position || 0), :desc)
        |> Enum.map(&%{id: to_string(&1.id), name: &1.name, position: &1.position || 0})

      {:ok, roles}
    end
  end

  defp snowflake(value) when is_integer(value), do: {:ok, value}

  defp snowflake(value) when is_binary(value) do
    case Integer.parse(value) do
      {id, ""} -> {:ok, id}
      _ -> {:error, :invalid_guild_id}
    end
  end

  defp snowflake(_value), do: {:error, :invalid_guild_id}
end
