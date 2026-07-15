defmodule Ddbm.Workers.RiotBettingWorkerTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting
  alias Ddbm.Betting.Match
  alias Ddbm.Economy
  alias Ddbm.Economy.LedgerEntry
  alias Ddbm.Lolstats
  alias Ddbm.Workers.RiotBettingWorker

  @guild "riot-guild"

  setup do
    prev_client = Application.get_env(:ddbm, Ddbm.Lolstats.Client, [])
    prev_guild = Application.get_env(:ddbm, :riot_betting_guild_id)

    Application.put_env(
      :ddbm,
      Ddbm.Lolstats.Client,
      Keyword.put(prev_client, :base_url, "http://lolstats.test")
    )

    Application.put_env(:ddbm, :riot_betting_guild_id, @guild)

    on_exit(fn ->
      Application.put_env(:ddbm, Ddbm.Lolstats.Client, prev_client)
      Application.put_env(:ddbm, :riot_betting_guild_id, prev_guild)
    end)

    :ok
  end

  ## Helpers

  defp link!(discord_id, display_name, puuids) do
    {:ok, link} =
      Lolstats.upsert_link(%{
        discord_user_id: discord_id,
        display_name: display_name,
        puuids: Jason.encode!(puuids)
      })

    link
  end

  defp game(overrides \\ %{}) do
    Map.merge(
      %{
        "game_id" => "111",
        "platform_id" => "NA1",
        "riot_match_id" => "NA1_111",
        "game_start_time" => 1_760_000_000_000,
        "queue_id" => 420,
        "players" => [
          %{
            "puuid" => "puuid-a",
            "display_name" => "Alice",
            "champion_id" => 64,
            "team_id" => 100
          }
        ]
      },
      overrides
    )
  end

  # Stubs both endpoints: /api/live serves `games`, /api/matches/:id/result
  # serves from the `results` map (missing key -> 404, like lolstats before
  # ingestion).
  defp stub_api(games, opts \\ []) do
    updated_at = Keyword.get(opts, :updated_at, DateTime.utc_now())
    results = Keyword.get(opts, :results, %{})

    Req.Test.stub(Ddbm.Lolstats.Client, fn conn ->
      case conn.path_info do
        ["api", "live"] ->
          Req.Test.json(conn, %{
            "updated_at" => updated_at && DateTime.to_iso8601(updated_at),
            "games" => games
          })

        ["api", "matches", match_id, "result"] ->
          case Map.get(results, match_id) do
            nil -> conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{"detail" => "not found"})
            result -> Req.Test.json(conn, result)
          end
      end
    end)
  end

  defp result(overrides \\ %{}) do
    Map.merge(
      %{
        "match_id" => "NA1_111",
        "game_duration_seconds" => 1800,
        "remake" => false,
        "participants" => [%{"puuid" => "puuid-a", "win" => true, "team_id" => 100}]
      },
      overrides
    )
  end

  defp only_auto_match do
    [match] = Betting.list_auto_pending_matches()
    match
  end

  defp ledger_count(reason) do
    LedgerEntry |> where([e], e.reason == ^reason) |> Repo.aggregate(:count)
  end

  ## Opening

  describe "auto-open" do
    test "opens a match for a linked friend in an allowlisted queue" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])

      assert :ok = RiotBettingWorker.tick(@guild)

      match = only_auto_match()
      assert match.auto
      assert match.state == "open"
      assert match.auto_status == "watching"
      assert match.created_by == "system"
      assert match.subject_discord_id == "d-alice"
      assert match.guild_id == @guild
      assert match.riot_game_id == "111"
      assert match.riot_platform_id == "NA1"
      assert match.riot_match_id == "NA1_111"
      assert match.title =~ "Alice"
      assert DateTime.compare(match.locks_at, DateTime.utc_now()) == :gt
    end

    test "is idempotent across ticks (one match per riot game)" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])

      assert :ok = RiotBettingWorker.tick(@guild)
      assert :ok = RiotBettingWorker.tick(@guild)

      assert length(Betting.list_auto_pending_matches()) == 1
    end

    test "skips games in non-allowlisted queues" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game(%{"queue_id" => 450})])

      assert :ok = RiotBettingWorker.tick(@guild)
      assert Betting.list_auto_pending_matches() == []
    end

    test "skips games with no linked players" do
      stub_api([game()])

      assert :ok = RiotBettingWorker.tick(@guild)
      assert Betting.list_auto_pending_matches() == []
    end

    test "skips games where linked friends are on opposite teams" do
      link!("d-alice", "Alice", ["puuid-a"])
      link!("d-bob", "Bob", ["puuid-b"])

      players = [
        %{"puuid" => "puuid-a", "display_name" => "Alice", "champion_id" => 1, "team_id" => 100},
        %{"puuid" => "puuid-b", "display_name" => "Bob", "champion_id" => 2, "team_id" => 200}
      ]

      stub_api([game(%{"players" => players})])

      assert :ok = RiotBettingWorker.tick(@guild)
      assert Betting.list_auto_pending_matches() == []
    end

    test "same-team friends: subject is the first link by display name" do
      link!("d-zoe", "Zoe", ["puuid-z"])
      link!("d-alice", "Alice", ["puuid-a"])

      players = [
        %{"puuid" => "puuid-z", "display_name" => "Zoe", "champion_id" => 1, "team_id" => 100},
        %{"puuid" => "puuid-a", "display_name" => "Alice", "champion_id" => 2, "team_id" => 100}
      ]

      stub_api([game(%{"players" => players})])

      assert :ok = RiotBettingWorker.tick(@guild)
      assert only_auto_match().subject_discord_id == "d-alice"
    end

    test "disabled links are ignored" do
      link = link!("d-alice", "Alice", ["puuid-a"])
      {:ok, _} = Lolstats.set_enabled(link, false)
      stub_api([game()])

      assert :ok = RiotBettingWorker.tick(@guild)
      assert Betting.list_auto_pending_matches() == []
    end
  end

  ## End detection

  describe "end detection" do
    test "marks the match awaiting result once the game leaves a fresh feed" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])
      :ok = RiotBettingWorker.tick(@guild)

      stub_api([])
      assert :ok = RiotBettingWorker.tick(@guild)

      match = only_auto_match()
      assert match.auto_status == "awaiting_result"
      assert match.game_ended_at != nil
    end

    test "a stale feed does not trigger end detection" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])
      :ok = RiotBettingWorker.tick(@guild)

      stale = DateTime.add(DateTime.utc_now(), -600, :second)
      stub_api([], updated_at: stale)
      assert :ok = RiotBettingWorker.tick(@guild)

      assert only_auto_match().auto_status == "watching"
    end

    test "a null updated_at counts as stale" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])
      :ok = RiotBettingWorker.tick(@guild)

      stub_api([], updated_at: nil)
      assert :ok = RiotBettingWorker.tick(@guild)

      assert only_auto_match().auto_status == "watching"
    end
  end

  ## Result polling

  describe "result polling" do
    # Opens a match, adds win/lose bets, and flips it to awaiting_result.
    defp awaiting_match_with_bets do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])
      :ok = RiotBettingWorker.tick(@guild)

      match = only_auto_match()
      {:ok, _} = Betting.place_bet(match, "winner", "win", 100)
      {:ok, _} = Betting.place_bet(match, "loser", "lose", 100)

      stub_api([])
      :ok = RiotBettingWorker.tick(@guild)
      only_auto_match()
    end

    test "resolves from the result and pays winners" do
      match = awaiting_match_with_bets()
      assert match.auto_status == "awaiting_result"

      stub_api([], results: %{"NA1_111" => result()})
      assert :ok = RiotBettingWorker.tick(@guild)

      resolved = Betting.get_match(match.id)
      assert resolved.state == "resolved"
      assert resolved.outcome == "win"
      assert resolved.resolved_by == "system"
      refute Betting.pending_confirmation?(resolved)

      # Winner: 500 grant - 100 stake + 200 payout (stake + matched winnings).
      assert Economy.balance("winner") == 600
      assert Economy.balance("loser") == 400
      assert Betting.get_user_bet(match.id, "winner").status == "won"
      assert Betting.get_user_bet(match.id, "loser").status == "lost"
    end

    test "a subject loss resolves the match lose" do
      match = awaiting_match_with_bets()

      loss =
        result(%{"participants" => [%{"puuid" => "puuid-a", "win" => false, "team_id" => 100}]})

      stub_api([], results: %{"NA1_111" => loss})
      assert :ok = RiotBettingWorker.tick(@guild)

      resolved = Betting.get_match(match.id)
      assert resolved.state == "resolved"
      assert resolved.outcome == "lose"
    end

    test "a remake cancels the match and refunds bets" do
      match = awaiting_match_with_bets()

      stub_api([], results: %{"NA1_111" => result(%{"remake" => true})})
      assert :ok = RiotBettingWorker.tick(@guild)

      assert Betting.get_match(match.id).state == "canceled"
      assert Economy.balance("winner") == 500
      assert Economy.balance("loser") == 500
      assert Betting.get_user_bet(match.id, "winner").status == "refunded"
    end

    test "a sub-300s game counts as a remake even without the flag" do
      match = awaiting_match_with_bets()

      stub_api([], results: %{"NA1_111" => result(%{"game_duration_seconds" => 200})})
      assert :ok = RiotBettingWorker.tick(@guild)

      assert Betting.get_match(match.id).state == "canceled"
    end

    test "keeps awaiting while the result 404s within the timeout" do
      match = awaiting_match_with_bets()

      stub_api([])
      assert :ok = RiotBettingWorker.tick(@guild)

      still = Betting.get_match(match.id)
      assert still.auto_status == "awaiting_result"
      assert still.state in ["open", "locked"]
    end

    test "abandons after the timeout and broadcasts a notice" do
      match = awaiting_match_with_bets()
      Betting.subscribe()

      # Backdate the game end past the 45-minute result timeout.
      overdue =
        DateTime.utc_now()
        |> DateTime.add(-46 * 60, :second)
        |> DateTime.truncate(:second)

      {:ok, _} =
        Betting.get_match(match.id)
        |> Match.auto_status_changeset(%{game_ended_at: overdue})
        |> Repo.update()

      stub_api([])
      assert :ok = RiotBettingWorker.tick(@guild)

      abandoned = Betting.get_match(match.id)
      assert abandoned.auto_status == "abandoned"
      # Still resolvable manually; nothing was paid or refunded.
      assert abandoned.state in ["open", "locked"]
      assert Economy.balance("winner") == 400

      assert_receive {:betting_notice, @guild, text}
      assert text =~ "##{match.id}"

      # Abandoned matches are not re-polled/re-notified on later ticks.
      assert :ok = RiotBettingWorker.tick(@guild)
      refute_receive {:betting_notice, _, _}
    end
  end

  ## Guards

  describe "perform/1 guards" do
    test "no-ops when the client is not configured" do
      prev = Application.get_env(:ddbm, Ddbm.Lolstats.Client, [])
      Application.put_env(:ddbm, Ddbm.Lolstats.Client, Keyword.delete(prev, :base_url))
      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Lolstats.Client, prev) end)

      assert :ok = RiotBettingWorker.perform(%Oban.Job{args: %{}})
    end

    test "no-ops when no betting guild is configured" do
      Application.put_env(:ddbm, :riot_betting_guild_id, nil)
      assert :ok = RiotBettingWorker.perform(%Oban.Job{args: %{}})
    end

    test "a feed error leaves everything untouched" do
      link!("d-alice", "Alice", ["puuid-a"])
      stub_api([game()])
      :ok = RiotBettingWorker.tick(@guild)

      Req.Test.stub(Ddbm.Lolstats.Client, fn conn ->
        conn |> Plug.Conn.put_status(500) |> Req.Test.json(%{"detail" => "boom"})
      end)

      assert :ok = RiotBettingWorker.tick(@guild)
      assert only_auto_match().auto_status == "watching"
      assert ledger_count("bet_payout") == 0
    end
  end
end
