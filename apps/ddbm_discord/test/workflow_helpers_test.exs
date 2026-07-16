defmodule DdbmDiscord.WorkflowHelpersTest do
  use DdbmDiscord.DataCase, async: false

  alias Ddbm.Discord
  alias DdbmDiscord.{MemberSync, MessageUpsert}

  test "member sync consistently prefers a guild nickname" do
    user = %{
      id: 123,
      username: "alice",
      discriminator: "0",
      global_name: "Alice Global",
      avatar: "avatar-hash"
    }

    assert {:ok, _member} = MemberSync.upsert(user, 456, %{nick: "Alice Guild"})

    assert %{display_name: "Alice Guild", guild_id: "456", discord_id: "123"} =
             Discord.get_member("123", "456")
  end

  test "message upsert normalizes stored snowflakes and identifies creates and updates" do
    expect(DiscordApiMock, :create_message, fn 10, content: "hello" ->
      {:ok, %{id: 20}}
    end)

    expect(DiscordApiMock, :edit_message, fn 10, 20, content: "updated" ->
      {:ok, %{id: 20}}
    end)

    assert {:created, %{id: 20}} = MessageUpsert.upsert("10", nil, content: "hello")
    assert {:updated, %{id: 20}} = MessageUpsert.upsert("10", "20", content: "updated")
  end
end
