defmodule DdbmDiscord.MemberSync do
  @moduledoc """
  Keeps the local Discord member cache current from gateway, Nostrum cache,
  and REST payloads.
  """

  alias Ddbm.Discord
  alias DdbmDiscord.DiscordApi
  alias Nostrum.Cache.UserCache

  @doc "Upserts a known Discord user, optionally using a guild member nickname."
  def upsert(user, guild_id, member \\ nil) do
    Discord.upsert_member(%{
      discord_id: to_string(user.id),
      username: user.username,
      discriminator: user.discriminator,
      display_name: nickname(member) || user.global_name,
      avatar: user.avatar,
      guild_id: to_string(guild_id)
    })
  end

  @doc """
  Resolves a user cache-first and upserts it. A supplied guild member avoids a
  REST request; otherwise REST is used to pick up the current nickname.
  """
  def fetch_and_upsert(guild_id, user_id, member \\ nil)

  def fetch_and_upsert(guild_id, user_id, member) when not is_nil(member) do
    case UserCache.get(user_id) do
      {:ok, user} -> upsert(user, guild_id, member)
      {:error, _reason} -> fetch_member_and_upsert(guild_id, user_id)
    end
  end

  def fetch_and_upsert(guild_id, user_id, nil) do
    case UserCache.get(user_id) do
      {:ok, user} ->
        case DiscordApi.guild_member(guild_id, user_id) do
          {:ok, member} -> upsert(user, guild_id, member)
          {:error, _reason} -> upsert(user, guild_id)
        end

      {:error, _reason} ->
        fetch_member_and_upsert(guild_id, user_id)
    end
  end

  defp fetch_member_and_upsert(guild_id, user_id) do
    case DiscordApi.guild_member(guild_id, user_id) do
      {:ok, member} -> upsert(member.user, guild_id, member)
      {:error, reason} -> {:error, reason}
    end
  end

  defp nickname(%{nick: nick}), do: nick
  defp nickname(_member), do: nil
end
