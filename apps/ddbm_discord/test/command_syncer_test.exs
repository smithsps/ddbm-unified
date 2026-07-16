defmodule DdbmDiscord.CommandSyncerTest do
  @moduledoc """
  Verifies the slash-command sync sends the full command set to the configured
  guild through the `DiscordApi` seam.
  """

  use ExUnit.Case, async: false

  import Mox

  alias DdbmDiscord.DiscordApiMock

  setup :set_mox_global
  setup :verify_on_exit!

  test "registers every command, including the bet subcommands" do
    previous_guild = Application.get_env(:ddbm_discord, :guild_id)
    previous_app = Application.get_env(:ddbm_discord, :app_id)
    Application.put_env(:ddbm_discord, :guild_id, 424_242)
    Application.put_env(:ddbm_discord, :app_id, 111_222)

    on_exit(fn ->
      Application.put_env(:ddbm_discord, :guild_id, previous_guild)
      Application.put_env(:ddbm_discord, :app_id, previous_app)
    end)

    test_pid = self()

    expect(DiscordApiMock, :bulk_overwrite_guild_commands, fn app_id, guild_id, commands ->
      send(test_pid, {:synced, app_id, guild_id, commands})
      {:ok, commands}
    end)

    pid = start_supervised!(DdbmDiscord.CommandSyncer)
    send(pid, :sync_commands)

    assert_receive {:synced, 111_222, 424_242, commands}, 2_000

    names = Enum.map(commands, & &1.name)

    for name <- ["give", "balance", "daily", "bet"] do
      assert name in names, "expected /#{name} to be registered"
    end

    refute "token-admin" in names

    bet = Enum.find(commands, &(&1.name == "bet"))
    subcommands = Enum.map(bet.options, & &1.name)

    for sub <- ["open", "place", "mine", "lock", "resolve", "cancel"] do
      assert sub in subcommands, "expected /bet #{sub} to be registered"
    end


    open = Enum.find(bet.options, &(&1.name == "open"))
    assert Enum.any?(open.options, &(&1.name == "auto_resolve" and &1.type == 5))
  end
end
