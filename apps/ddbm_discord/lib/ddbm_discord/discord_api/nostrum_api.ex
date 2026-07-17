defmodule DdbmDiscord.DiscordApi.NostrumApi do
  @moduledoc """
  Production `DdbmDiscord.DiscordApi` implementation delegating to Nostrum.
  """

  @behaviour DdbmDiscord.DiscordApi

  alias Nostrum.Api

  @impl true
  def create_interaction_response(interaction, response),
    do: Api.Interaction.create_response(interaction, response)

  @impl true
  def delete_interaction_response(interaction), do: Api.Interaction.delete_response(interaction)

  @impl true
  def create_message(channel_id, options), do: Api.Message.create(channel_id, options)

  @impl true
  def edit_message(channel_id, message_id, options),
    do: Api.Message.edit(channel_id, message_id, options)

  @impl true
  def delete_message(channel_id, message_id), do: Api.Message.delete(channel_id, message_id)

  @impl true
  def bulk_overwrite_guild_commands(app_id, guild_id, commands),
    do: Api.ApplicationCommand.bulk_overwrite_guild_commands(app_id, guild_id, commands)

  @impl true
  def guild_member(guild_id, user_id), do: Api.Guild.member(guild_id, user_id)

  @impl true
  def guild_roles(guild_id), do: Api.Guild.roles(guild_id)

  @impl true
  def add_member_role(guild_id, user_id, role_id),
    do: Api.Guild.add_member_role(guild_id, user_id, role_id)

  @impl true
  def remove_member_role(guild_id, user_id, role_id),
    do: Api.Guild.remove_member_role(guild_id, user_id, role_id)
end
