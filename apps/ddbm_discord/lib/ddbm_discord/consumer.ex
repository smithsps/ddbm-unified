defmodule DdbmDiscord.Consumer do
  @moduledoc """
  Handles Discord gateway events from Nostrum.
  """

  use Nostrum.Consumer
  require Logger

  alias DdbmDiscord.Commands.{Give, Token, TokenAdmin, Register, Unregister, Balance, Daily, Bet}
  alias DdbmDiscord.{BetInteractions, RoleMenuInteractions}
  alias Ddbm.Discord

  @impl true
  def handle_event({:READY, data, _ws_state}) do
    Logger.info("Discord bot connected as #{data.user.username}")

    # Close any stream sessions left open by a previous run (bot restart, or a
    # stream that stopped while we were offline). Leaving them open wedges
    # `Discord.streaming?/2` at true forever, blocking all future tracking.
    case Discord.close_all_open_streams() do
      [] ->
        :ok

      closed ->
        Logger.info("Closed #{length(closed)} stale open stream session(s) on startup")
    end
  end

  @impl true
  def handle_event({:INTERACTION_CREATE, interaction, _ws_state}) do
    # Cache the user who triggered the interaction
    cache_interaction_user(interaction)

    handle_interaction(interaction)
  end

  @impl true
  def handle_event({:GUILD_MEMBER_UPDATE, {guild_id, _old_member, new_member}, _ws_state}) do
    # Cache member updates in real-time (username, avatar, nickname changes)
    cache_member_update(guild_id, new_member)
  end

  @impl true
  def handle_event({:PRESENCE_UPDATE, {guild_id, _old_presence, new_presence}, _ws_state}) do
    # Track streaming activity
    handle_presence_update(guild_id, new_presence)
  end

  @impl true
  def handle_event({:VOICE_STATE_UPDATE, voice_state, _ws_state}) do
    # Track "Go Live" screen shares
    handle_voice_state(voice_state)
  end

  @impl true
  def handle_event(_event) do
    :noop
  end

  # Dispatch on the interaction type first: application commands (2) carry
  # `data.name`, while message components (3) and modal submits (5) carry
  # `data.custom_id` and would otherwise mis-route through the command fallback.
  defp handle_interaction(%{type: 2} = interaction), do: handle_command(interaction)
  defp handle_interaction(%{type: 3} = interaction), do: handle_button(interaction)
  defp handle_interaction(%{type: 5} = interaction), do: BetInteractions.handle_modal(interaction)
  defp handle_interaction(_interaction), do: :noop

  # Component buttons are routed by their custom_id prefix: role-menu buttons
  # ("rr:") go to RoleMenuInteractions, everything else to betting.
  defp handle_button(%{data: %{custom_id: "rr:" <> _}} = interaction),
    do: RoleMenuInteractions.handle_button(interaction)

  defp handle_button(interaction), do: BetInteractions.handle_button(interaction)

  defp handle_command(%{data: %{name: "give"}} = interaction) do
    Give.execute(interaction)
  end

  defp handle_command(%{data: %{name: "token"}} = interaction) do
    Token.execute(interaction)
  end

  defp handle_command(%{data: %{name: "token-admin"}} = interaction) do
    TokenAdmin.execute(interaction)
  end

  defp handle_command(%{data: %{name: "register"}} = interaction) do
    Register.execute(interaction)
  end

  defp handle_command(%{data: %{name: "unregister"}} = interaction) do
    Unregister.execute(interaction)
  end

  defp handle_command(%{data: %{name: "balance"}} = interaction) do
    Balance.execute(interaction)
  end

  defp handle_command(%{data: %{name: "daily"}} = interaction) do
    Daily.execute(interaction)
  end

  defp handle_command(%{data: %{name: "bet"}} = interaction) do
    Bet.execute(interaction)
  end

  defp handle_command(interaction) do
    Logger.warning("Unknown command: #{inspect(interaction.data.name)}")
  end

  defp cache_interaction_user(interaction) do
    if interaction.user && interaction.guild_id do
      user = interaction.user
      member = interaction.member

      attrs = %{
        discord_id: to_string(user.id),
        username: user.username,
        discriminator: user.discriminator,
        display_name: (member && member.nick) || user.global_name,
        avatar: user.avatar,
        guild_id: to_string(interaction.guild_id)
      }

      Discord.upsert_member(attrs)
    end
  end

  defp cache_member_update(guild_id, member) do
    # Member struct only has user_id, need to get full user from cache or API
    alias Nostrum.Cache.UserCache

    case UserCache.get(member.user_id) do
      {:ok, user} ->
        attrs = %{
          discord_id: to_string(user.id),
          username: user.username,
          discriminator: user.discriminator,
          display_name: member.nick || user.global_name,
          avatar: user.avatar,
          guild_id: to_string(guild_id)
        }

        Discord.upsert_member(attrs)

      {:error, _} ->
        # User not in cache, fetch from API
        case DdbmDiscord.DiscordApi.guild_member(guild_id, member.user_id) do
          {:ok, full_member} ->
            user = full_member.user

            attrs = %{
              discord_id: to_string(user.id),
              username: user.username,
              discriminator: user.discriminator,
              display_name: full_member.nick || user.global_name,
              avatar: user.avatar,
              guild_id: to_string(guild_id)
            }

            Discord.upsert_member(attrs)

          {:error, _} ->
            # Failed to fetch, skip this update
            :ok
        end
    end
  end

  # Stream tracking is split between two gateway signals that must not clobber
  # each other:
  #
  #   * Presence activities (type 1) — Twitch/YouTube-linked streaming statuses.
  #     "Go Live" screen shares NEVER appear here.
  #   * Voice states — "Go Live" is signaled by `self_stream`. These sessions
  #     get platform "discord".
  #
  # Each path only ends sessions it owns (by platform), so a mute toggle can't
  # kill a Twitch session and an idle presence update can't kill a Go Live one.
  defp handle_presence_update(guild_id, presence) do
    # Activity type 1 = Streaming
    user_id = presence.user.id

    streaming_activity =
      Enum.find(presence.activities || [], fn activity ->
        activity.type == 1
      end)

    open_session = Discord.get_open_stream(user_id, guild_id)

    case {streaming_activity, open_session} do
      {nil, %{platform: platform}} when platform != "discord" ->
        # User stopped streaming
        Discord.end_stream(user_id, guild_id)
        Logger.info("User #{user_id} stopped streaming in guild #{guild_id}")

      {nil, _} ->
        # Not presence-streaming, and any open session belongs to Go Live
        # voice tracking.
        :noop

      {activity, nil} ->
        # Raw gateway activity maps only contain the keys Discord actually sent,
        # so every optional field must go through Map.get to avoid a KeyError.
        url = Map.get(activity, :url)

        attrs = %{
          discord_id: to_string(user_id),
          guild_id: to_string(guild_id),
          stream_url: url,
          stream_name: activity.name,
          game_name: activity.name,
          platform: extract_platform(url),
          details: Map.get(activity, :details),
          state: Map.get(activity, :state),
          started_at: extract_timestamp(activity) || DateTime.utc_now()
        }

        Discord.start_stream(attrs)
        Logger.info("User #{user_id} started streaming in guild #{guild_id}: #{activity.name}")

      {activity, session} ->
        # User is still streaming and we have a record. Keep it a single
        # session, but update mutable details if they switched games/title.
        maybe_update_open_stream(session, user_id, guild_id, activity)
    end
  end

  defp handle_voice_state(%{guild_id: nil}), do: :noop

  defp handle_voice_state(voice_state) do
    user_id = voice_state.user_id
    guild_id = voice_state.guild_id
    open_session = Discord.get_open_stream(user_id, guild_id)
    live? = voice_state.self_stream == true and not is_nil(voice_state.channel_id)

    cond do
      live? and is_nil(open_session) ->
        Discord.start_stream(%{
          discord_id: to_string(user_id),
          guild_id: to_string(guild_id),
          stream_name: "Go Live",
          game_name: current_game(user_id, guild_id),
          platform: "discord",
          started_at: DateTime.utc_now()
        })

        Logger.info("User #{user_id} went live in guild #{guild_id}")

      not live? and match?(%{platform: "discord"}, open_session) ->
        Discord.end_stream(user_id, guild_id)
        Logger.info("User #{user_id} stopped their Go Live in guild #{guild_id}")

      true ->
        # Mute/deafen churn while live, or a session owned by presence tracking.
        :noop
    end
  end

  # Voice states carry no activity, so the streamed game comes from the
  # presence cache (nil when the user has no game activity).
  defp current_game(user_id, guild_id) do
    case Nostrum.Cache.PresenceCache.get(guild_id, user_id) do
      {:ok, %{activities: activities}} ->
        Enum.find_value(activities || [], fn activity ->
          if activity.type == 0, do: activity.name
        end)

      _ ->
        nil
    end
  end

  defp maybe_update_open_stream(session, user_id, guild_id, activity) do
    url = Map.get(activity, :url)

    new_attrs = %{
      stream_url: url,
      stream_name: activity.name,
      game_name: activity.name,
      platform: extract_platform(url),
      details: Map.get(activity, :details),
      state: Map.get(activity, :state)
    }

    changed? =
      session.stream_name != new_attrs.stream_name or
        session.game_name != new_attrs.game_name or
        session.details != new_attrs.details or
        session.state != new_attrs.state or
        session.stream_url != new_attrs.stream_url

    if changed? do
      Discord.update_stream(session, new_attrs)
      Logger.info("User #{user_id} updated stream details in guild #{guild_id}: #{activity.name}")
    else
      :noop
    end
  end

  # A type-1 activity without a url (rare) — distinct from "discord", which is
  # reserved for voice-state Go Live sessions.
  defp extract_platform(nil), do: "unknown"

  defp extract_platform(url) do
    cond do
      String.contains?(url, "twitch.tv") -> "twitch"
      String.contains?(url, "youtube.com") or String.contains?(url, "youtu.be") -> "youtube"
      true -> "unknown"
    end
  end

  defp extract_timestamp(activity) do
    case Map.get(activity, :timestamps) do
      %{start: start_ms} when is_integer(start_ms) ->
        DateTime.from_unix!(start_ms, :millisecond)

      _ ->
        nil
    end
  end
end
