defmodule DdbmDiscord.ConsumerStreamTest do
  @moduledoc """
  Drives presence-based stream tracking through `Consumer.handle_event/1` with
  raw gateway-shaped payloads (activity maps only contain keys Discord sent).
  """

  # SQLite cannot take concurrent writers, so DB-touching tests stay sync.
  use DdbmDiscord.DataCase, async: false
  use Oban.Testing, repo: Ddbm.Repo

  alias Ddbm.Discord
  alias Ddbm.Workers.StreamRewardWorker
  alias DdbmDiscord.Consumer

  @user_id 700_000_001
  @guild_id 4242

  defp presence_update(activities) do
    payload = {@guild_id, nil, %{user: %{id: @user_id}, activities: activities}}
    Consumer.handle_event({:PRESENCE_UPDATE, payload, nil})
  end

  defp voice_update(attrs) do
    payload =
      Map.merge(
        %{guild_id: @guild_id, channel_id: 999, user_id: @user_id, self_stream: false},
        attrs
      )

    Consumer.handle_event({:VOICE_STATE_UPDATE, payload, nil})
  end

  test "a bare type-1 activity (only type and name) starts a session" do
    presence_update([%{type: 1, name: "League of Legends"}])

    session = Discord.get_open_stream(@user_id, @guild_id)
    assert session
    assert session.discord_id == to_string(@user_id)
    assert session.game_name == "League of Legends"
    assert session.platform == "unknown"
    assert session.stream_url == nil
  end

  test "a Twitch activity records url, platform, details, and start time" do
    started_ms = System.os_time(:millisecond) - 60_000

    presence_update([
      %{
        type: 1,
        name: "Twitch",
        url: "https://twitch.tv/someone",
        details: "ranked grind",
        state: "League of Legends",
        timestamps: %{start: started_ms}
      }
    ])

    session = Discord.get_open_stream(@user_id, @guild_id)
    assert session.platform == "twitch"
    assert session.stream_url == "https://twitch.tv/someone"
    assert session.details == "ranked grind"
    # The column stores whole seconds, so compare at second precision.
    assert DateTime.to_unix(session.started_at) == div(started_ms, 1000)
  end

  test "switching games updates the open session in place" do
    presence_update([%{type: 1, name: "League of Legends"}])
    session = Discord.get_open_stream(@user_id, @guild_id)

    presence_update([%{type: 1, name: "Dota 2", details: "ranked"}])

    updated = Discord.get_open_stream(@user_id, @guild_id)
    assert updated.id == session.id
    assert updated.game_name == "Dota 2"
    assert updated.details == "ranked"
  end

  test "stopping the stream closes the session and enqueues the reward job" do
    presence_update([%{type: 1, name: "League of Legends"}])
    session = Discord.get_open_stream(@user_id, @guild_id)

    presence_update([])

    assert Discord.get_open_stream(@user_id, @guild_id) == nil

    assert_enqueued(
      worker: StreamRewardWorker,
      args: %{stream_session_id: session.id}
    )
  end

  test "non-streaming activities are ignored" do
    presence_update([%{type: 0, name: "League of Legends"}])

    assert Discord.get_open_stream(@user_id, @guild_id) == nil
  end

  describe "Go Live via voice states" do
    test "self_stream in a channel starts a discord-platform session" do
      voice_update(%{self_stream: true})

      session = Discord.get_open_stream(@user_id, @guild_id)
      assert session
      assert session.platform == "discord"
      assert session.stream_name == "Go Live"
    end

    test "voice churn while live does not duplicate or end the session" do
      voice_update(%{self_stream: true})
      session = Discord.get_open_stream(@user_id, @guild_id)

      voice_update(%{self_stream: true, self_mute: true})

      assert Discord.get_open_stream(@user_id, @guild_id).id == session.id
    end

    test "stopping the share ends the session and enqueues the reward" do
      voice_update(%{self_stream: true})
      session = Discord.get_open_stream(@user_id, @guild_id)

      voice_update(%{self_stream: false})

      assert Discord.get_open_stream(@user_id, @guild_id) == nil

      assert_enqueued(
        worker: StreamRewardWorker,
        args: %{stream_session_id: session.id}
      )
    end

    test "leaving the voice channel ends the session even with self_stream still set" do
      voice_update(%{self_stream: true})

      voice_update(%{self_stream: true, channel_id: nil})

      assert Discord.get_open_stream(@user_id, @guild_id) == nil
    end

    test "voice updates never end presence-tracked sessions" do
      presence_update([%{type: 1, name: "Twitch", url: "https://twitch.tv/someone"}])

      voice_update(%{self_stream: false})

      assert Discord.get_open_stream(@user_id, @guild_id)
    end

    test "presence updates never end Go Live sessions" do
      voice_update(%{self_stream: true})

      # e.g. the streamer closes their game / goes idle mid-share
      presence_update([])

      assert Discord.get_open_stream(@user_id, @guild_id)
    end
  end

  test ":READY closes stale open sessions and enqueues their rewards" do
    {:ok, stale} =
      Discord.start_stream(%{
        discord_id: "700000009",
        guild_id: to_string(@guild_id),
        game_name: "League of Legends",
        platform: "discord",
        started_at: DateTime.add(DateTime.utc_now(), -3600, :second)
      })

    Consumer.handle_event({:READY, %{user: %{username: "ddbm-dev"}}, nil})

    assert Discord.get_open_stream("700000009", @guild_id) == nil

    assert_enqueued(
      worker: StreamRewardWorker,
      args: %{stream_session_id: stale.id}
    )
  end
end
