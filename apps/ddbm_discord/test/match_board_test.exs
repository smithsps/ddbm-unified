defmodule DdbmDiscord.MatchBoardTest do
  @moduledoc """
  Exercises the full board lifecycle against a running `MatchBoard`: post on
  open, edit on bet and state changes, results message on resolve. Discord
  calls are stubbed globally (the GenServer makes them, not the test process).
  """

  use DdbmDiscord.DataCase, async: false

  alias Ddbm.Betting
  alias DdbmDiscord.MatchBoard

  @channel_id 555_000_111
  @message_id 987_654

  setup :set_mox_global

  setup do
    previous = Application.get_env(:ddbm_discord, :bot_channel_id)
    previous_guild = Application.get_env(:ddbm_discord, :guild_id)
    Application.put_env(:ddbm_discord, :bot_channel_id, @channel_id)
    Application.put_env(:ddbm_discord, :guild_id, 42)

    on_exit(fn ->
      Application.put_env(:ddbm_discord, :bot_channel_id, previous)
      Application.put_env(:ddbm_discord, :guild_id, previous_guild)
    end)

    start_supervised!(MatchBoard)

    test_pid = self()

    stub(DiscordApiMock, :create_message, fn channel_id, opts ->
      send(test_pid, {:create_message, channel_id, opts})
      {:ok, %{id: @message_id}}
    end)

    stub(DiscordApiMock, :edit_message, fn channel_id, message_id, opts ->
      send(test_pid, {:edit_message, channel_id, message_id, opts})
      {:ok, %{id: message_id}}
    end)

    stub(DiscordApiMock, :delete_message, fn channel_id, message_id ->
      send(test_pid, {:delete_message, channel_id, message_id})
      {:ok}
    end)

    :ok
  end

  test "posts on open, edits on bets, and announces winners on resolve" do
    {:ok, match} =
      Betting.open_match(%{
        guild_id: "42",
        title: "ranked promos",
        created_by: "801",
        option_win_label: "Simon",
        option_lose_label: "Vougz"
      })

    assert_receive {:create_message, @channel_id, opts}, 2_000
    assert opts[:flags] == 32_768
    assert [_container] = opts[:components]

    # The posted message id must be stored so later changes edit in place.
    wait_until(fn -> Betting.get_match(match.id).discord_message_id == "#{@message_id}" end)

    {:ok, _bet} = Betting.place_bet(match, "802", "win", 100)
    assert_receive {:edit_message, @channel_id, @message_id, edit_opts}, 2_000
    assert edit_opts[:content] == nil
    assert edit_opts[:embeds] == []
    assert "**Simon · 100 🪙**\n802 · 100" in contents(edit_opts[:components])

    {:ok, :resolved, _} = Betting.resolve_match(Betting.get_match(match.id), "win", "801")

    assert_receive {:edit_message, @channel_id, @message_id, resolved_opts}, 2_000
    assert resolved_opts[:content] == nil
    assert resolved_opts[:embeds] == []
    assert Enum.any?(contents(resolved_opts[:components]), &String.starts_with?(&1, "**Payouts**"))
    assert Enum.any?(contents(resolved_opts[:components]), &String.contains?(&1, "🏁 Simon takes it"))
    assert buttons(resolved_opts[:components]) == []

    # One-sided pile-on: 802 gets stake (100) + capped winnings (100) back.
    assert_receive {:create_message, @channel_id, results_opts}, 2_000
    assert results_opts[:content] =~ "resolved: **Simon**"
    refute results_opts[:content] =~ "resolved: **WIN**"
    assert results_opts[:content] =~ "<@802> won 100 coins"
    refute results_opts[:content] =~ "stake"

    wait_until(fn ->
      Betting.get_match(match.id).discord_result_message_id == "#{@message_id}"
    end)
  end

  test "settling a market nobody bet on deletes the embed and stays silent" do
    {:ok, match} = Betting.open_match(%{guild_id: "42", title: "duo queue", created_by: "801"})

    assert_receive {:create_message, @channel_id, _opts}, 2_000
    wait_until(fn -> Betting.get_match(match.id).discord_message_id == "#{@message_id}" end)

    {:ok, _} = Betting.cancel_match(Betting.get_match(match.id), "801")

    assert_receive {:delete_message, @channel_id, @message_id}, 2_000
    wait_until(fn -> Betting.get_match(match.id).discord_message_id == nil end)

    refute_receive {:create_message, _, _}, 200
  end

  test "continues rendering later matches after one render raises" do
    {:ok, calls} = Agent.start_link(fn -> [:raise, :ok] end)
    test_pid = self()

    stub(DiscordApiMock, :create_message, fn channel_id, opts ->
      case Agent.get_and_update(calls, fn [result | rest] -> {result, rest} end) do
        :raise ->
          send(test_pid, :first_create_attempted)
          raise "boom"

        :ok ->
          send(test_pid, {:create_message, channel_id, opts})
          {:ok, %{id: @message_id}}
      end
    end)

    {:ok, _first_match} =
      Betting.open_match(%{guild_id: "42", title: "broken render", created_by: "801"})

    assert_receive :first_create_attempted, 2_000
    assert Process.alive?(Process.whereis(MatchBoard))

    {:ok, _second_match} =
      Betting.open_match(%{guild_id: "42", title: "healthy render", created_by: "801"})

    assert_receive {:create_message, @channel_id, _opts}, 2_000
    assert Process.alive?(Process.whereis(MatchBoard))
  end

  defp wait_until(fun, timeout \\ 2_000) do
    wait_until_deadline(fun, System.monotonic_time(:millisecond) + timeout)
  end

  defp wait_until_deadline(fun, deadline) do
    cond do
      fun.() ->
        :ok

      System.monotonic_time(:millisecond) > deadline ->
        flunk("condition never became true")

      true ->
        Process.sleep(20)
        wait_until_deadline(fun, deadline)
    end
  end

  defp contents(components) do
    Enum.flat_map(components, fn
      %{type: 10, content: content} -> [content]
      %{components: children} when is_list(children) -> contents(children)
      _component -> []
    end)
  end

  defp buttons(components) do
    Enum.flat_map(components, fn
      %{type: 2} = button ->
        [button]

      %{accessory: %{type: 2} = button} = component ->
        [button | buttons(Map.get(component, :components) || [])]

      %{components: children} when is_list(children) ->
        buttons(children)

      _component ->
        []
    end)
  end
end
