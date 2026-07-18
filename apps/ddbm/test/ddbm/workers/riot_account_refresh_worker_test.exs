defmodule Ddbm.Workers.RiotAccountRefreshWorkerTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Riot
  alias Ddbm.Riot.{Client, RateLimiter}
  alias Ddbm.Workers.RiotAccountRefreshWorker

  setup do
    RateLimiter.reset()
    :ok
  end

  test "perform refreshes linked Riot accounts" do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

    {:ok, account} =
      Riot.create_account(link, %{
        puuid: "p1",
        game_name: "Old",
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    Req.Test.stub(Client, fn conn ->
      Req.Test.json(conn, %{"puuid" => "p1", "gameName" => "Current", "tagLine" => "TAG"})
    end)

    assert :ok = RiotAccountRefreshWorker.perform(%Oban.Job{})
    assert %{game_name: "Current", tag_line: "TAG"} = Riot.get_account!(account.id)
  end

  test "perform is a no-op when Riot is unconfigured" do
    previous = Application.get_env(:ddbm, Client)
    Application.put_env(:ddbm, Client, Keyword.put(previous, :api_key, nil))
    on_exit(fn -> Application.put_env(:ddbm, Client, previous) end)

    Req.Test.stub(Client, fn _conn -> flunk("the Riot client should not be called") end)

    assert :ok = RiotAccountRefreshWorker.perform(%Oban.Job{})
  end
end
