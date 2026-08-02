defmodule DdbmDiscord.RecordRoleReconcilerTest do
  use DdbmDiscord.DataCase, async: false

  alias Ddbm.Betting.{Bet, Match, RecordHolder}
  alias DdbmDiscord.RecordRoleReconciler

  @guild_id 42
  @channel_id 99
  @oracle_role_id 501

  setup :set_mox_global

  setup do
    previous_guild = Application.get_env(:ddbm_discord, :guild_id)
    previous_channel = Application.get_env(:ddbm_discord, :betting_channel_id)
    Application.put_env(:ddbm_discord, :guild_id, @guild_id)
    Application.put_env(:ddbm_discord, :betting_channel_id, @channel_id)

    on_exit(fn ->
      Application.put_env(:ddbm_discord, :guild_id, previous_guild)
      Application.put_env(:ddbm_discord, :betting_channel_id, previous_channel)
    end)

    :ok
  end

  test "initial backfill assigns silently and a later transfer announces once" do
    holder = insert_holder("100")
    test_pid = self()

    stub(DiscordApiMock, :guild_roles, fn @guild_id -> {:ok, roles()} end)

    stub(DiscordApiMock, :add_member_role, fn @guild_id, user_id, @oracle_role_id ->
      send(test_pid, {:added, user_id})
      {:ok}
    end)

    stub(DiscordApiMock, :remove_member_role, fn @guild_id, user_id, @oracle_role_id ->
      send(test_pid, {:removed, user_id})
      {:ok}
    end)

    stub(DiscordApiMock, :create_message, fn @channel_id, opts ->
      send(test_pid, {:announcement, opts[:content]})
      {:ok, %{id: 1}}
    end)

    pid = start_supervised!(RecordRoleReconciler)
    assert_receive {:added, "100"}, 2_000
    refute_receive {:announcement, _}, 100

    wait_until(fn -> Repo.reload!(holder).discord_role_user_id == "100" end)

    insert_oracle_picks("200", ~w(won won won won lost), 20)

    send(pid, :reconcile)
    assert_receive {:removed, "100"}, 2_000
    assert_receive {:added, "200"}, 2_000
    assert_receive {:announcement, content}, 2_000
    assert content =~ "Betting Oracle"
    assert content =~ "<@200>"
    refute_receive {:announcement, _}, 100
  end

  test "a failed Discord assignment remains pending and retries" do
    holder = insert_holder("100")
    test_pid = self()
    {:ok, counter} = Agent.start_link(fn -> 0 end)

    stub(DiscordApiMock, :guild_roles, fn @guild_id -> {:ok, roles()} end)

    stub(DiscordApiMock, :add_member_role, fn @guild_id, "100", @oracle_role_id ->
      attempt = Agent.get_and_update(counter, &{&1, &1 + 1})
      send(test_pid, {:attempt, attempt})
      if attempt == 0, do: {:error, :temporary}, else: {:ok}
    end)

    stub(DiscordApiMock, :remove_member_role, fn _, _, _ -> {:ok} end)
    stub(DiscordApiMock, :create_message, fn _, _ -> {:ok, %{id: 1}} end)

    pid = start_supervised!(RecordRoleReconciler)
    assert_receive {:attempt, 0}, 2_000
    assert Repo.reload!(holder).discord_role_user_id == nil

    send(pid, :reconcile)
    assert_receive {:attempt, 1}, 2_000
    wait_until(fn -> Repo.reload!(holder).discord_role_user_id == "100" end)
  end

  defp insert_holder(user_id) do
    # Keep the fixture authoritative under startup recalculation while making
    # Oracle the only qualifying record (no active streak or positive profit).
    insert_oracle_picks(user_id, ~w(won lost won lost won), 0)

    %RecordHolder{}
    |> RecordHolder.changeset(%{
      guild_id: to_string(@guild_id),
      record: "oracle",
      user_id: user_id,
      metric: 10_000,
      details: %{"recent_wins" => 5, "recent_picks" => 5}
    })
    |> Repo.insert!()
  end

  defp insert_oracle_picks(user_id, statuses, offset) do
    for {status, sequence} <- Enum.with_index(statuses, 1) do
      sequence = sequence + offset
      ended_at = DateTime.add(~U[2026-01-01 00:00:00Z], sequence, :second)

      match =
        Repo.insert!(%Match{
          guild_id: to_string(@guild_id),
          title: "Eligible #{sequence}",
          created_by: "system",
          state: "resolved",
          outcome: "win",
          locks_at: ended_at,
          game_ended_at: ended_at,
          type: "league",
          riot_match_id: "riot-#{user_id}-#{sequence}",
          resolved_by: "system"
        })

      Repo.insert!(%Bet{
        match_id: match.id,
        user_id: user_id,
        side: if(status == "won", do: "win", else: "lose"),
        amount: 10,
        payout: 0,
        status: status
      })
    end
  end

  defp roles do
    [
      %{id: @oracle_role_id, name: "betting-oracle"},
      %{id: 502, name: "betting-hot-hand"},
      %{id: 503, name: "betting-high-roller"}
    ]
  end

  defp wait_until(fun, timeout \\ 2_000) do
    deadline = System.monotonic_time(:millisecond) + timeout
    do_wait(fun, deadline)
  end

  defp do_wait(fun, deadline) do
    cond do
      fun.() -> :ok
      System.monotonic_time(:millisecond) > deadline -> flunk("condition never became true")
      true -> Process.sleep(20) && do_wait(fun, deadline)
    end
  end
end
