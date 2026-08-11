defmodule DdbmDiscord.DiscordApi.NostrumApi do
  @moduledoc """
  Production `DdbmDiscord.DiscordApi` implementation delegating to Nostrum.

  Every call is bounded by BoundedCall — see its moduledoc for why.
  """

  @behaviour DdbmDiscord.DiscordApi

  alias DdbmDiscord.BoundedCall
  alias Nostrum.Api

  @impl true
  def create_interaction_response(interaction, response),
    do:
      bounded("create_interaction_response", fn ->
        Api.Interaction.create_response(interaction, response)
      end)

  @impl true
  def delete_interaction_response(interaction),
    do:
      bounded("delete_interaction_response", fn ->
        Api.Interaction.delete_response(interaction)
      end)

  @impl true
  def create_message(channel_id, options),
    do: bounded("create_message", fn -> Api.Message.create(channel_id, options) end)

  @impl true
  def edit_message(channel_id, message_id, options),
    do: bounded("edit_message", fn -> Api.Message.edit(channel_id, message_id, options) end)

  @impl true
  def delete_message(channel_id, message_id),
    do: bounded("delete_message", fn -> Api.Message.delete(channel_id, message_id) end)

  @impl true
  def bulk_overwrite_guild_commands(app_id, guild_id, commands),
    do:
      bounded("bulk_overwrite_guild_commands", fn ->
        Api.ApplicationCommand.bulk_overwrite_guild_commands(app_id, guild_id, commands)
      end)

  @impl true
  def guild_member(guild_id, user_id),
    do: bounded("guild_member", fn -> Api.Guild.member(guild_id, user_id) end)

  @impl true
  def guild_roles(guild_id), do: bounded("guild_roles", fn -> Api.Guild.roles(guild_id) end)

  @impl true
  def add_member_role(guild_id, user_id, role_id),
    do:
      bounded("add_member_role", fn ->
        Api.Guild.add_member_role(guild_id, user_id, role_id)
      end)

  @impl true
  def remove_member_role(guild_id, user_id, role_id),
    do:
      bounded("remove_member_role", fn ->
        Api.Guild.remove_member_role(guild_id, user_id, role_id)
      end)

  @timeout_ms 15_000

  defp bounded(label, fun),
    do: BoundedCall.run(fun, label: label, timeout_ms: @timeout_ms)
end
