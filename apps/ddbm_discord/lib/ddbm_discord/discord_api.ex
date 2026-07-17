defmodule DdbmDiscord.DiscordApi do
  @moduledoc """
  Seam over the Nostrum REST API. Every outbound Discord call in this app goes
  through here so tests can swap in a mock via the `:ddbm_discord, :discord_api`
  application env (defaults to `DdbmDiscord.DiscordApi.NostrumApi`).

  Gateway caches (`Nostrum.Cache.*`) are not part of the seam — only calls that
  hit Discord's HTTP API.
  """

  @type snowflake :: integer() | String.t()

  @callback create_interaction_response(interaction :: struct() | map(), response :: map()) ::
              {:ok} | {:ok, term()} | {:error, term()}

  @callback delete_interaction_response(interaction :: struct() | map()) ::
              {:ok} | {:error, term()}

  @callback create_message(channel_id :: snowflake(), options :: keyword()) ::
              {:ok, struct()} | {:error, term()}

  @callback edit_message(
              channel_id :: snowflake(),
              message_id :: snowflake(),
              options :: keyword()
            ) :: {:ok, struct()} | {:error, term()}

  @callback delete_message(channel_id :: snowflake(), message_id :: snowflake()) ::
              {:ok} | {:error, term()}

  @callback bulk_overwrite_guild_commands(
              app_id :: snowflake(),
              guild_id :: snowflake(),
              commands :: [map()]
            ) :: {:ok, [map()]} | {:error, term()}

  @callback guild_member(guild_id :: snowflake(), user_id :: snowflake()) ::
              {:ok, struct()} | {:error, term()}

  @callback guild_roles(guild_id :: snowflake()) ::
              {:ok, [struct()]} | {:error, term()}

  @callback add_member_role(
              guild_id :: snowflake(),
              user_id :: snowflake(),
              role_id :: snowflake()
            ) :: {:ok} | {:error, term()}

  @callback remove_member_role(
              guild_id :: snowflake(),
              user_id :: snowflake(),
              role_id :: snowflake()
            ) :: {:ok} | {:error, term()}

  def create_interaction_response(interaction, response),
    do: impl().create_interaction_response(interaction, response)

  def delete_interaction_response(interaction),
    do: impl().delete_interaction_response(interaction)

  def create_message(channel_id, options), do: impl().create_message(channel_id, options)

  def edit_message(channel_id, message_id, options),
    do: impl().edit_message(channel_id, message_id, options)

  def delete_message(channel_id, message_id),
    do: impl().delete_message(channel_id, message_id)

  def bulk_overwrite_guild_commands(app_id, guild_id, commands),
    do: impl().bulk_overwrite_guild_commands(app_id, guild_id, commands)

  def guild_member(guild_id, user_id), do: impl().guild_member(guild_id, user_id)

  def guild_roles(guild_id), do: impl().guild_roles(guild_id)

  def add_member_role(guild_id, user_id, role_id),
    do: impl().add_member_role(guild_id, user_id, role_id)

  def remove_member_role(guild_id, user_id, role_id),
    do: impl().remove_member_role(guild_id, user_id, role_id)

  defp impl do
    Application.get_env(:ddbm_discord, :discord_api, DdbmDiscord.DiscordApi.NostrumApi)
  end
end
