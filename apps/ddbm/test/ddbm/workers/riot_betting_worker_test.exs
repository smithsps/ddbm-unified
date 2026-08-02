defmodule Ddbm.Workers.RiotBettingWorkerTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.{Betting, Economy, Riot}
  alias Ddbm.Betting.Match
  alias Ddbm.Riot.{Client, MatchCache, RateLimiter}
  alias Ddbm.Workers.RiotBettingWorker

  @guild "riot-guild"

  setup do
    RateLimiter.reset()
    MatchCache.clear()
    :ok
  end

  defp watched_account!(discord_id \\ "subject", puuid \\ "puuid-a", opts \\ []) do
    {:ok, link} =
      Riot.upsert_link(%{
        discord_user_id: discord_id,
        display_name: Keyword.get(opts, :name, "Alice")
      })

    {:ok, account} =
      Riot.create_account(link, %{
        puuid: puuid,
        game_name: "Alice",
        tag_line: "NA1",
        platform_id: "NA1",
        regional_route: "AMERICAS",
        auto_watch: Keyword.get(opts, :watch, true),
        privacy_hidden: Keyword.get(opts, :privacy, false)
      })

    {link, account}
  end

  defp live_game(overrides \\ %{}) do
    started = DateTime.add(DateTime.utc_now(), -60, :second) |> DateTime.to_unix(:millisecond)

    Map.merge(
      %{
        "gameId" => 111,
        "platformId" => "NA1",
        "gameQueueConfigId" => 420,
        "gameStartTime" => started,
        "participants" => [%{"puuid" => "puuid-a", "teamId" => 100, "championId" => 1}]
      },
      overrides
    )
  end

  defp match_detail(overrides \\ %{}) do
    started = DateTime.add(DateTime.utc_now(), -1_800, :second) |> DateTime.to_unix(:millisecond)
    ended = DateTime.add(DateTime.utc_now(), -30, :second) |> DateTime.to_unix(:millisecond)

    base = %{
      "metadata" => %{"matchId" => "NA1_111"},
      "info" => %{
        "gameId" => 111,
        "platformId" => "NA1",
        "queueId" => 420,
        "gameStartTimestamp" => started,
        "gameEndTimestamp" => ended,
        "gameDuration" => 1_770,
        "participants" => [%{"puuid" => "puuid-a", "win" => true, "teamId" => 100}]
      }
    }

    deep_merge(base, overrides)
  end

  defp stub(handler), do: Req.Test.stub(Client, handler)

  test "discovery opens once with an authoritative five-minute lock and exact subject" do
    watched_account!()
    stub(fn conn -> Req.Test.json(conn, live_game()) end)

    assert :ok = RiotBettingWorker.tick(@guild)
    [match] = Betting.list_auto_pending_matches()
    assert match.subject_puuid == "puuid-a"
    assert match.type == "league"
    assert match.riot_match_id == "NA1_111"
    assert match.riot_regional_route == "AMERICAS"
    assert [%{champion_id: 1}] = match.subjects
    assert DateTime.diff(match.locks_at, match.game_started_at, :second) == 300

    assert :ok = RiotBettingWorker.tick(@guild)
    assert length(Betting.list_auto_pending_matches()) == 1
  end

  test "late, invalid-start, wrong-queue, and privacy-hidden games do not open" do
    {_link, account} = watched_account!()

    for game <- [
          live_game(%{
            "gameStartTime" =>
              DateTime.add(DateTime.utc_now(), -301, :second) |> DateTime.to_unix(:millisecond)
          }),
          live_game(%{"gameStartTime" => 0}),
          live_game(%{"gameQueueConfigId" => 450})
        ] do
      Riot.record_poll(account, %{next_poll_at: nil})

      Ddbm.Repo.update_all(from(a in Ddbm.Riot.RiotAccount, where: a.id == ^account.id),
        set: [next_poll_at: nil]
      )

      stub(fn conn -> Req.Test.json(conn, game) end)
      RiotBettingWorker.tick(@guild)
    end

    assert Betting.list_auto_pending_matches() == []

    {:ok, hidden} = Riot.set_privacy_hidden(account, true)
    refute hidden.auto_watch
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    assert Betting.list_auto_pending_matches() == []
  end

  test "same-team watched participants share one market and are all represented" do
    watched_account!("one", "p1", name: "One")
    watched_account!("two", "p2", name: "Two")
    players = [%{"puuid" => "p1", "teamId" => 100}, %{"puuid" => "p2", "teamId" => 100}]
    stub(fn conn -> Req.Test.json(conn, live_game(%{"participants" => players})) end)

    RiotBettingWorker.tick(@guild)

    [match] = Betting.list_auto_pending_matches()
    assert match.title == "Will One & Two win? (League)"
    assert Enum.map(match.subjects, & &1.discord_user_id) |> Enum.sort() == ["one", "two"]
    assert {:error, :subject_must_bet_win} = Betting.place_bet(match, "two", "lose", 50)
  end

  test "opposing linked teams skip" do
    watched_account!("one", "p1", name: "One")
    watched_account!("two", "p2", name: "Two")
    players = [%{"puuid" => "p1", "teamId" => 100}, %{"puuid" => "p2", "teamId" => 200}]
    stub(fn conn -> Req.Test.json(conn, live_game(%{"participants" => players})) end)
    RiotBettingWorker.tick(@guild)
    assert Betting.list_auto_pending_matches() == []
  end

  test "two consecutive game disappearances settle from Match-v5 using stored puuid" do
    watched_account!()
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    [opened] = Betting.list_auto_pending_matches()
    {:ok, _} = Betting.place_bet(opened, "winner", "win", 100)
    {:ok, _} = Betting.place_bet(opened, "loser", "lose", 100)
    due!(opened)

    stub(fn conn ->
      case conn.request_path do
        "/lol/spectator/v5/active-games/by-summoner/puuid-a" ->
          conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{})

        "/lol/match/v5/matches/NA1_111" ->
          Req.Test.json(conn, match_detail())
      end
    end)

    RiotBettingWorker.tick(@guild)

    assert %{state: "open", auto_status: "watching", riot_tracking_misses: 1} =
             Betting.get_match(opened.id)

    assert Economy.balance("winner") == 400

    due!(opened)
    RiotBettingWorker.tick(@guild)

    assert %{state: "resolved", outcome: "win", riot_tracking_misses: 2} =
             Betting.get_match(opened.id)

    assert Economy.balance("winner") == 600
  end

  test "one disappearance stays watching and the second waits for Match-v5" do
    watched_account!()
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    [opened] = Betting.list_auto_pending_matches()
    due!(opened)

    stub(fn conn -> conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{}) end)
    RiotBettingWorker.tick(@guild)

    assert %{
             state: "open",
             auto_status: "watching",
             riot_tracking_misses: 1,
             next_riot_poll_at: next_poll
           } = Betting.get_match(opened.id)

    assert next_poll

    due!(opened)
    RiotBettingWorker.tick(@guild)

    assert %{state: "open", auto_status: "awaiting_result", riot_tracking_misses: 2} =
             Betting.get_match(opened.id)
  end

  test "a successful spectator poll resets the consecutive miss counter" do
    watched_account!()
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    [opened] = Betting.list_auto_pending_matches()
    due!(opened)

    stub(fn conn -> conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{}) end)
    RiotBettingWorker.tick(@guild)
    assert Betting.get_match(opened.id).riot_tracking_misses == 1

    due!(opened)
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)

    assert %{auto_status: "watching", riot_tracking_misses: 0} =
             Betting.get_match(opened.id)
  end

  test "spectator errors and rate limits do not increment tracking misses" do
    watched_account!()
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    [opened] = Betting.list_auto_pending_matches()
    due!(opened)

    stub(fn conn -> conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{}) end)
    RiotBettingWorker.tick(@guild)
    assert Betting.get_match(opened.id).riot_tracking_misses == 1

    for status <- [503, 429] do
      due!(opened)
      stub(fn conn -> conn |> Plug.Conn.put_status(status) |> Req.Test.json(%{}) end)
      RiotBettingWorker.tick(@guild)
      assert Betting.get_match(opened.id).riot_tracking_misses == 1
    end
  end

  test "remakes cancel and refund" do
    watched_account!()
    started = DateTime.add(DateTime.utc_now(), -200, :second)

    {:ok, match} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "remake",
        subject_discord_id: "subject",
        subject_puuid: "puuid-a",
        riot_game_id: "111",
        riot_match_id: "NA1_111",
        riot_platform_id: "NA1",
        riot_regional_route: "AMERICAS",
        game_started_at: started,
        locks_at: DateTime.add(started, 300, :second)
      })

    {:ok, _} = Betting.place_bet(match, "bettor", "win", 100)
    {:ok, ended} = Betting.mark_game_ended(match, DateTime.utc_now())
    due!(ended)
    stub(fn conn -> Req.Test.json(conn, match_detail(%{"info" => %{"gameDuration" => 200}})) end)
    RiotBettingWorker.tick(@guild)
    assert Betting.get_match(match.id).state == "canceled"
    assert Economy.balance("bettor") == 500
  end

  test "missing duration is treated as a remake and refunded" do
    watched_account!()
    started = DateTime.add(DateTime.utc_now(), -200, :second)

    {:ok, match} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "missing duration",
        subject_discord_id: "subject",
        subject_puuid: "puuid-a",
        riot_game_id: "111",
        riot_match_id: "NA1_111",
        riot_platform_id: "NA1",
        riot_regional_route: "AMERICAS",
        game_started_at: started,
        locks_at: DateTime.add(started, 300, :second)
      })

    {:ok, _} = Betting.place_bet(match, "bettor", "win", 100)
    {:ok, ended} = Betting.mark_game_ended(match, DateTime.utc_now())
    due!(ended)
    stub(fn conn -> Req.Test.json(conn, match_detail(%{"info" => %{"gameDuration" => nil}})) end)
    RiotBettingWorker.tick(@guild)
    assert Betting.get_match(match.id).state == "canceled"
    assert Economy.balance("bettor") == 500
  end

  test "legacy awaiting-result matches use route and subject fallbacks" do
    watched_account!()
    started = DateTime.add(DateTime.utc_now(), -1_800, :second)

    {:ok, match} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "legacy",
        subject_discord_id: "subject",
        subject_puuid: "puuid-a",
        riot_game_id: "111",
        riot_match_id: "NA1_111",
        riot_platform_id: "NA1",
        riot_regional_route: "AMERICAS",
        game_started_at: started,
        locks_at: DateTime.add(started, 300, :second)
      })

    {:ok, ended} = Betting.mark_game_ended(match, DateTime.add(DateTime.utc_now(), -60, :second))

    Match
    |> where([m], m.id == ^ended.id)
    |> Ddbm.Repo.update_all(
      set: [
        subject_puuid: nil,
        riot_regional_route: nil,
        game_started_at: nil,
        next_riot_poll_at: nil
      ]
    )

    stub(fn conn -> Req.Test.json(conn, match_detail()) end)
    assert :ok = RiotBettingWorker.tick(@guild)
    assert %{state: "resolved", outcome: "win"} = Betting.get_match(match.id)
  end

  test "legacy watching matches poll linked accounts instead of a nil subject" do
    watched_account!("subject", "puuid-a", watch: false)
    started = DateTime.add(DateTime.utc_now(), -120, :second)

    {:ok, match} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "legacy live",
        subject_discord_id: "subject",
        subject_puuid: "puuid-a",
        riot_game_id: "111",
        riot_match_id: "NA1_111",
        riot_platform_id: "NA1",
        riot_regional_route: "AMERICAS",
        game_started_at: started,
        locks_at: DateTime.add(started, 300, :second)
      })

    Match
    |> where([m], m.id == ^match.id)
    |> Ddbm.Repo.update_all(
      set: [subject_puuid: nil, game_started_at: nil, next_riot_poll_at: nil]
    )

    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    assert %{auto_status: "watching", riot_tracking_misses: 0} = Betting.get_match(match.id)
  end

  test "malformed legacy result rows do not crash or block the tick" do
    watched_account!("subject", "puuid-a", watch: false)
    started = DateTime.add(DateTime.utc_now(), -1_800, :second)

    {:ok, match} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "malformed legacy",
        subject_discord_id: "subject",
        subject_puuid: "puuid-a",
        riot_game_id: "111",
        riot_match_id: "UNKNOWN_111",
        riot_platform_id: nil,
        riot_regional_route: nil,
        game_started_at: started,
        locks_at: DateTime.add(started, 300, :second)
      })

    {:ok, ended} = Betting.mark_game_ended(match, DateTime.utc_now())
    due!(ended)
    assert :ok = RiotBettingWorker.tick(@guild)

    assert %{auto_status: "awaiting_result", state: "open", next_riot_poll_at: next} =
             Betting.get_match(match.id)

    assert next
  end

  test "transient result errors never abandon an overdue match" do
    watched_account!()
    started = DateTime.add(DateTime.utc_now(), -7_200, :second)

    {:ok, match} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "outage",
        subject_discord_id: "subject",
        subject_puuid: "puuid-a",
        riot_game_id: "111",
        riot_match_id: "NA1_111",
        riot_platform_id: "NA1",
        riot_regional_route: "AMERICAS",
        game_started_at: started,
        locks_at: DateTime.add(started, 300, :second)
      })

    {:ok, ended} =
      Betting.mark_game_ended(match, DateTime.add(DateTime.utc_now(), -3_600, :second))

    due!(ended)
    stub(fn conn -> conn |> Plug.Conn.put_status(503) |> Req.Test.json(%{}) end)
    RiotBettingWorker.tick(@guild)
    assert %{auto_status: "awaiting_result", state: "open"} = Betting.get_match(match.id)
  end

  test "manual history resolves privacy-hidden non-watched accounts and late locks cancel" do
    {_link, account} = watched_account!("subject", "puuid-a", watch: false, privacy: true)

    {:ok, market} =
      Betting.open_match(%{
        guild_id: @guild,
        title: "manual",
        created_by: "creator",
        subject_discord_id: "subject",
        type: "league",
        locks_in_minutes: 0
      })

    Ddbm.Repo.update_all(
      from(m in Match, where: m.id == ^market.id),
      set: [inserted_at: DateTime.add(market.inserted_at, -120, :second)]
    )

    market = Betting.get_match(market.id)

    started = DateTime.add(market.inserted_at, -60, :second)

    detail =
      match_detail(%{
        "info" => %{"gameStartTimestamp" => DateTime.to_unix(started, :millisecond)}
      })

    stub(fn conn ->
      case conn.request_path do
        "/lol/match/v5/matches/by-puuid/puuid-a/ids" -> Req.Test.json(conn, ["NA1_111"])
        "/lol/match/v5/matches/NA1_111" -> Req.Test.json(conn, detail)
      end
    end)

    RiotBettingWorker.tick(@guild)

    assert %{state: "resolved", subject_puuid: "puuid-a", riot_regional_route: "AMERICAS"} =
             Betting.get_match(market.id)

    refute account.auto_watch

    {:ok, late} =
      Betting.open_match(%{
        guild_id: @guild,
        title: "late",
        created_by: "other",
        subject_discord_id: "subject",
        type: "league",
        locks_in_minutes: 0
      })

    late_start = DateTime.add(late.locks_at, -301, :second)

    Match
    |> where([m], m.id == ^late.id)
    |> Ddbm.Repo.update_all(set: [inserted_at: DateTime.add(late_start, 60, :second)])

    MatchCache.clear()

    late_detail =
      match_detail(%{
        "metadata" => %{"matchId" => "NA1_222"},
        "info" => %{
          "gameId" => 222,
          "gameStartTimestamp" => DateTime.to_unix(late_start, :millisecond)
        }
      })

    stub(fn conn ->
      if String.ends_with?(conn.request_path, "/ids"),
        do: Req.Test.json(conn, ["NA1_222"]),
        else: Req.Test.json(conn, late_detail)
    end)

    RiotBettingWorker.tick(@guild)
    assert Betting.get_match(late.id).state == "canceled"
  end

  test "manual history accepts queues outside the discovery allowlist" do
    watched_account!("subject", "puuid-a", watch: false)

    {:ok, market} =
      Betting.open_match(%{
        guild_id: @guild,
        title: "manual ARAM",
        created_by: "creator",
        subject_discord_id: "subject",
        type: "league",
        locks_in_minutes: 0
      })

    Ddbm.Repo.update_all(from(m in Match, where: m.id == ^market.id),
      set: [inserted_at: DateTime.add(market.inserted_at, -120, :second)]
    )

    market = Betting.get_match(market.id)
    started = DateTime.add(market.inserted_at, -60, :second)

    detail =
      match_detail(%{
        "info" => %{
          "queueId" => 450,
          "gameStartTimestamp" => DateTime.to_unix(started, :millisecond)
        }
      })

    stub(fn conn ->
      if String.ends_with?(conn.request_path, "/ids"),
        do: Req.Test.json(conn, ["NA1_111"]),
        else: Req.Test.json(conn, detail)
    end)

    RiotBettingWorker.tick(@guild)
    assert %{state: "resolved", outcome: "win"} = Betting.get_match(market.id)
  end

  test "manual search uses the tracked timeout rather than result timeout" do
    watched_account!("subject", "puuid-a", watch: false)

    {:ok, market} =
      Betting.open_match(%{
        guild_id: @guild,
        title: "long search",
        created_by: "creator",
        subject_discord_id: "subject",
        type: "league",
        locks_in_minutes: 0
      })

    Match
    |> where([m], m.id == ^market.id)
    |> Ddbm.Repo.update_all(
      set: [
        inserted_at: DateTime.add(market.inserted_at, -60 * 60, :second),
        next_riot_poll_at: nil
      ]
    )

    stub(fn conn -> Req.Test.json(conn, []) end)
    RiotBettingWorker.tick(@guild)
    assert %{auto_status: "searching", state: "open"} = Betting.get_match(market.id)
  end

  test "quota exhaustion defers discovery without preventing due settlement" do
    watched_account!()
    for i <- 0..79, do: assert(:ok = RateLimiter.acquire(:discovery, i * 1_001))
    stub(fn conn -> Req.Test.json(conn, live_game()) end)
    RiotBettingWorker.tick(@guild)
    [account] = Riot.accounts_for_subject("subject")
    assert account.next_poll_at
    assert Betting.list_auto_pending_matches() == []
  end

  defp due!(match),
    do:
      Ddbm.Repo.update_all(from(m in Match, where: m.id == ^match.id),
        set: [next_riot_poll_at: nil]
      )

  defp deep_merge(left, right) do
    Map.merge(left, right, fn _key, a, b ->
      if is_map(a) and is_map(b), do: deep_merge(a, b), else: b
    end)
  end
end
