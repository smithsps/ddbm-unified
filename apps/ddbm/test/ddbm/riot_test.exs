defmodule Ddbm.RiotTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Riot
  alias Ddbm.Riot.{Client, MatchCache, RateLimiter}

  setup do
    RateLimiter.reset()
    MatchCache.clear()
    :ok
  end

  test "platforms map to their supported regional route" do
    assert Riot.regional_route("NA1") == "AMERICAS"
    assert Riot.regional_route("kr") == "ASIA"
    assert Riot.regional_route("EUW1") == "EUROPE"
    assert Riot.regional_route("OC1") == "SEA"
    assert Riot.regional_route("PBE1") == nil
  end

  test "invalid legacy routing values return errors instead of raising" do
    assert {:error, :invalid_route} = Client.match("NA1_1", nil)
    assert {:error, :invalid_platform} = Client.active_game(nil, nil)
    assert {:error, :invalid_platform} = Client.active_game_tracking(nil, nil)
  end

  test "verified Riot ID creation stores canonical casing and rejects duplicate puuids" do
    Req.Test.stub(Client, fn conn ->
      assert conn.request_path == "/riot/account/v1/accounts/by-riot-id/alice/na%201"

      Req.Test.json(conn, %{
        "puuid" => "canonical-puuid",
        "gameName" => "Alice",
        "tagLine" => "NA 1"
      })
    end)

    assert {:ok, {link, account}} =
             Riot.verify_and_upsert_link(
               %{discord_user_id: 123, display_name: "Alice bets"},
               "alice",
               "na 1",
               "na1"
             )

    assert link.discord_user_id == "123"
    assert account.game_name == "Alice"
    assert account.tag_line == "NA 1"
    assert account.platform_id == "NA1"
    assert account.regional_route == "AMERICAS"

    {:ok, other} = Riot.upsert_link(%{discord_user_id: "456", display_name: "Other"})

    assert {:error, changeset} =
             Riot.create_account(other, %{
               puuid: "canonical-puuid",
               platform_id: "NA1",
               regional_route: "AMERICAS"
             })

    assert %{puuid: ["has already been taken"]} = errors_on(changeset)
  end

  test "rename_link trims the label and preserves display name uniqueness" do
    {:ok, first} = Riot.upsert_link(%{discord_user_id: "1", display_name: "First"})
    {:ok, second} = Riot.upsert_link(%{discord_user_id: "2", display_name: "Second"})

    assert {:ok, renamed} = Riot.rename_link(first, "  Renamed  ")
    assert renamed.display_name == "Renamed"

    assert {:error, changeset} = Riot.rename_link(second, "Renamed")
    assert %{display_name: ["has already been taken"]} = errors_on(changeset)
  end

  test "refresh_all_accounts updates names, clears stale errors, and records missing accounts" do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

    {:ok, current} =
      Riot.create_account(link, %{
        puuid: "current",
        game_name: "Old Name",
        tag_line: "OLD",
        platform_id: "NA1",
        regional_route: "AMERICAS",
        last_error: "stale error"
      })

    {:ok, missing} =
      Riot.create_account(link, %{
        puuid: "missing",
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    Req.Test.stub(Client, fn conn ->
      case conn.request_path do
        "/riot/account/v1/accounts/by-puuid/current" ->
          Req.Test.json(conn, %{
            "puuid" => "current",
            "gameName" => "New Name",
            "tagLine" => "NEW"
          })

        "/riot/account/v1/accounts/by-puuid/missing" ->
          conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{})
      end
    end)

    assert :ok = Riot.refresh_all_accounts()

    assert %{game_name: "New Name", tag_line: "NEW", last_error: nil} =
             Riot.get_account!(current.id)

    assert Riot.get_account!(missing.id).last_error ==
             "Riot account no longer exists (deleted/transferred)"
  end

  test "refresh_all_accounts halts immediately when Riot rate limits the sweep" do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

    {:ok, first} =
      Riot.create_account(link, %{
        puuid: "first",
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    {:ok, second} =
      Riot.create_account(link, %{
        puuid: "second",
        game_name: "Unchanged",
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    Req.Test.stub(Client, fn conn ->
      assert conn.request_path == "/riot/account/v1/accounts/by-puuid/first"

      conn
      |> Plug.Conn.put_resp_header("retry-after", "2")
      |> Plug.Conn.put_status(429)
      |> Req.Test.json(%{})
    end)

    assert {:rate_limited, 2_000} = Riot.refresh_all_accounts()
    assert Riot.get_account!(first.id).last_error == nil
    assert Riot.get_account!(second.id).game_name == "Unchanged"
  end

  test "privacy disables watch and a privacy-hidden account cannot be watched" do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

    {:ok, account} =
      Riot.create_account(link, %{puuid: "p1", platform_id: "NA1", regional_route: "AMERICAS"})

    {:ok, watched} = Riot.set_auto_watch(account, true)
    {:ok, hidden} = Riot.set_privacy_hidden(watched, true)
    refute hidden.auto_watch
    assert hidden.privacy_hidden
    assert {:error, :privacy_hidden} = Riot.set_auto_watch(hidden, true)
  end

  test "admins can correct a migrated account platform and derived route" do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

    {:ok, account} =
      Riot.create_account(link, %{puuid: "p1", platform_id: "NA1", regional_route: "AMERICAS"})

    assert {:ok, corrected} = Riot.set_account_platform(account, "euw1")
    assert corrected.platform_id == "EUW1"
    assert corrected.regional_route == "EUROPE"
    assert {:error, :unsupported_platform} = Riot.set_account_platform(corrected, "PBE1")
  end

  test "link deletion cascades to normalized accounts" do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

    {:ok, account} =
      Riot.create_account(link, %{
        puuid: "cascade-puuid",
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    assert {:ok, _} = Riot.delete_link(link)
    assert Ddbm.Repo.get(Ddbm.Riot.RiotAccount, account.id) == nil
  end

  test "disabled links do not consume watch budget and enabling enforces the cap" do
    previous = Application.get_env(:ddbm, :riot_auto_watch_limit)
    Application.put_env(:ddbm, :riot_auto_watch_limit, 1)
    on_exit(fn -> Application.put_env(:ddbm, :riot_auto_watch_limit, previous) end)

    {:ok, link1} = Riot.upsert_link(%{discord_user_id: "1", display_name: "One"})

    {:ok, a1} =
      Riot.create_account(link1, %{puuid: "p1", platform_id: "NA1", regional_route: "AMERICAS"})

    {:ok, _} = Riot.set_auto_watch(a1, true)

    {:ok, link2} = Riot.upsert_link(%{discord_user_id: "2", display_name: "Two", enabled: false})

    {:ok, a2} =
      Riot.create_account(link2, %{
        puuid: "p2",
        platform_id: "NA1",
        regional_route: "AMERICAS",
        auto_watch: true
      })

    assert a2.auto_watch
    assert Riot.watched_count() == 1
    assert {:error, :watch_limit} = Riot.set_link_enabled(link2, true)
  end

  test "account and spectator responses are normalized and 404 is not-found" do
    Req.Test.stub(Client, fn conn ->
      case conn.request_path do
        "/riot/account/v1/accounts/by-puuid/a%2Fb" ->
          Req.Test.json(conn, %{"puuid" => "a/b", "gameName" => "A", "tagLine" => "B"})

        "/lol/spectator/v5/active-games/by-summoner/missing" ->
          conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{})
      end
    end)

    assert {:ok, %{puuid: "a/b", game_name: "A"}} = Client.account_by_puuid("a/b", "AMERICAS")
    assert {:error, :not_found} = Client.active_game("missing", "NA1")
  end

  test "429 retry-after pauses all classes and server errors are secret-safe" do
    Req.Test.stub(Client, fn conn ->
      conn
      |> Plug.Conn.put_resp_header("retry-after", "3")
      |> Plug.Conn.put_status(429)
      |> Req.Test.json(%{"token" => "test-riot-key"})
    end)

    assert {:error, {:rate_limited, 3_000}} = Client.active_game("p", "NA1")
    assert {:error, {:rate_limited, wait}} = Client.match_ids("p", "AMERICAS", 0)
    assert wait > 0
    refute inspect({:error, :retryable}) =~ "test-riot-key"
  end

  test "5xx failures are retryable without leaking response bodies" do
    Req.Test.stub(Client, fn conn ->
      conn |> Plug.Conn.put_status(503) |> Req.Test.json(%{"api_key" => "test-riot-key"})
    end)

    assert {:error, :retryable} = Client.account_by_puuid("p", "AMERICAS")
    refute inspect(Client.account_by_puuid("p", "AMERICAS")) =~ "test-riot-key"
  end

  test "rate limiter enforces short, long, and discovery allocations" do
    RateLimiter.reset()
    for i <- 0..17, do: assert(:ok = RateLimiter.acquire(:settlement, i))
    assert {:defer, _} = RateLimiter.acquire(:settlement, 18)

    RateLimiter.reset()
    for i <- 0..79, do: assert(:ok = RateLimiter.acquire(:discovery, i * 1_001))
    assert {:defer, _} = RateLimiter.acquire(:discovery, 80_100)
    assert :ok = RateLimiter.acquire(:settlement, 80_101)

    RateLimiter.reset()
    for i <- 0..97, do: assert(:ok = RateLimiter.acquire(:settlement, i * 1_001))
    assert {:defer, _} = RateLimiter.acquire(:settlement, 100_000)
  end
end
