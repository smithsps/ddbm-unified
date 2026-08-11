defmodule Ddbm.DiscordTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Discord

  @guild "guild-1"

  describe "close_all_open_streams/0" do
    test "closes every open session and leaves already-closed ones untouched" do
      {:ok, open1} =
        Discord.start_stream(%{
          discord_id: "u1",
          guild_id: @guild,
          started_at: DateTime.utc_now() |> DateTime.truncate(:second)
        })

      {:ok, open2} =
        Discord.start_stream(%{
          discord_id: "u2",
          guild_id: @guild,
          started_at: DateTime.utc_now() |> DateTime.truncate(:second)
        })

      ended_at = DateTime.utc_now() |> DateTime.add(-3600) |> DateTime.truncate(:second)

      {:ok, _closed} =
        Discord.start_stream(%{
          discord_id: "u3",
          guild_id: @guild,
          started_at: DateTime.add(ended_at, -600),
          ended_at: ended_at
        })

      closed = Discord.close_all_open_streams()

      assert length(closed) == 2
      assert Enum.all?(closed, &(not is_nil(&1.ended_at)))
      assert Enum.map(closed, & &1.id) |> Enum.sort() == Enum.sort([open1.id, open2.id])

      refute Discord.streaming?("u1", @guild)
      refute Discord.streaming?("u2", @guild)
    end
  end

  describe "get_open_stream/2 and update_stream/2" do
    test "updates the open session in place" do
      {:ok, session} =
        Discord.start_stream(%{
          discord_id: "u1",
          guild_id: @guild,
          game_name: "Game A",
          started_at: DateTime.utc_now() |> DateTime.truncate(:second)
        })

      open = Discord.get_open_stream("u1", @guild)
      assert open.id == session.id

      {:ok, updated} = Discord.update_stream(open, %{game_name: "Game B"})
      assert updated.id == session.id
      assert updated.game_name == "Game B"
      assert is_nil(updated.ended_at)
    end
  end

  describe "search_members/2 escapes LIKE wildcards" do
    setup do
      for {id, name} <- [{"a", "alice"}, {"b", "bob"}, {"c", "100%cool"}] do
        Discord.upsert_member(%{
          discord_id: id,
          guild_id: @guild,
          username: name,
          display_name: name
        })
      end

      :ok
    end

    test "a literal % only matches names containing a literal %" do
      results = Discord.search_members("%", @guild)
      names = Enum.map(results, & &1.username)

      assert "100%cool" in names
      refute "alice" in names
      refute "bob" in names
    end

    test "normal substring search still works" do
      results = Discord.search_members("ali", @guild)
      assert Enum.map(results, & &1.username) == ["alice"]
    end
  end

  test "display_name/2 uses a stable fallback when a member is unavailable" do
    assert Discord.display_name("missing-user", @guild) == "User missing-user"
  end
end
