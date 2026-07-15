defmodule Ddbm.LolstatsTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Lolstats
  alias Ddbm.Lolstats.{Client, RiotLink}

  defp configure_client do
    prev = Application.get_env(:ddbm, Ddbm.Lolstats.Client, [])

    Application.put_env(
      :ddbm,
      Ddbm.Lolstats.Client,
      Keyword.put(prev, :base_url, "http://lolstats.test")
    )

    on_exit(fn -> Application.put_env(:ddbm, Ddbm.Lolstats.Client, prev) end)
  end

  describe "upsert_link/1" do
    test "creates a link and updates it in place for the same discord id" do
      assert {:ok, %RiotLink{} = link} =
               Lolstats.upsert_link(%{discord_user_id: 123, display_name: "Alice"})

      # Discord ids are stored as strings.
      assert link.discord_user_id == "123"
      assert link.enabled
      assert RiotLink.puuid_list(link) == []

      assert {:ok, updated} =
               Lolstats.upsert_link(%{discord_user_id: "123", display_name: "AliceRenamed"})

      assert updated.id == link.id
      assert updated.display_name == "AliceRenamed"
      assert length(Lolstats.list_links()) == 1
    end

    test "rejects a duplicate display name on a different discord user" do
      {:ok, _} = Lolstats.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

      assert {:error, changeset} =
               Lolstats.upsert_link(%{discord_user_id: "2", display_name: "Alice"})

      assert %{display_name: _} = errors_on(changeset)
    end
  end

  describe "puuid_list/1" do
    test "decodes the stored JSON list" do
      {:ok, link} =
        Lolstats.upsert_link(%{
          discord_user_id: "1",
          display_name: "Alice",
          puuids: Jason.encode!(["p1", "p2"])
        })

      assert RiotLink.puuid_list(link) == ["p1", "p2"]
    end

    test "returns [] for undecodable or non-list content" do
      assert RiotLink.puuid_list(%RiotLink{puuids: "not json"}) == []
      assert RiotLink.puuid_list(%RiotLink{puuids: ~s({"a": 1})}) == []
      assert RiotLink.puuid_list(%RiotLink{puuids: nil}) == []
    end
  end

  describe "set_enabled/2 and delete_link/1" do
    test "toggles and deletes" do
      {:ok, link} = Lolstats.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

      assert {:ok, %RiotLink{enabled: false}} = Lolstats.set_enabled(link, false)
      assert {:ok, _} = Lolstats.delete_link(Lolstats.get_link!(link.id))
      assert Lolstats.list_links() == []
    end
  end

  describe "puuid_index/0" do
    test "maps every puuid of enabled links only" do
      {:ok, alice} =
        Lolstats.upsert_link(%{
          discord_user_id: "1",
          display_name: "Alice",
          puuids: Jason.encode!(["a1", "a2"])
        })

      {:ok, bob} =
        Lolstats.upsert_link(%{
          discord_user_id: "2",
          display_name: "Bob",
          puuids: Jason.encode!(["b1"])
        })

      {:ok, _} = Lolstats.set_enabled(bob, false)

      index = Lolstats.puuid_index()
      assert Map.keys(index) |> Enum.sort() == ["a1", "a2"]
      assert index["a1"].id == alice.id
    end
  end

  describe "sync_puuids/1" do
    test "stores the puuids fetched from the lolstats API" do
      configure_client()

      {:ok, link} = Lolstats.upsert_link(%{discord_user_id: "1", display_name: "Alice"})

      Req.Test.stub(Ddbm.Lolstats.Client, fn conn ->
        assert conn.request_path == "/api/players/Alice/accounts"
        Req.Test.json(conn, [%{"puuid" => "p1"}, %{"puuid" => "p2"}])
      end)

      assert {:ok, updated} = Lolstats.sync_puuids(link)
      assert RiotLink.puuid_list(updated) == ["p1", "p2"]
    end

    test "propagates a 404 as {:error, :not_found}" do
      configure_client()

      {:ok, link} = Lolstats.upsert_link(%{discord_user_id: "1", display_name: "Ghost"})

      Req.Test.stub(Ddbm.Lolstats.Client, fn conn ->
        conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{"detail" => "unknown player"})
      end)

      assert {:error, :not_found} = Lolstats.sync_puuids(link)
    end
  end

  describe "Client" do
    test "configured?/0 reflects the presence of a base_url" do
      prev = Application.get_env(:ddbm, Ddbm.Lolstats.Client, [])
      on_exit(fn -> Application.put_env(:ddbm, Ddbm.Lolstats.Client, prev) end)

      Application.put_env(:ddbm, Ddbm.Lolstats.Client, Keyword.delete(prev, :base_url))
      refute Client.configured?()

      Application.put_env(:ddbm, Ddbm.Lolstats.Client, Keyword.put(prev, :base_url, "http://x"))
      assert Client.configured?()
    end

    test "live_games/0 returns the feed body" do
      configure_client()

      Req.Test.stub(Ddbm.Lolstats.Client, fn conn ->
        assert conn.request_path == "/api/live"
        Req.Test.json(conn, %{"updated_at" => "2026-07-13T23:14:37Z", "games" => []})
      end)

      assert {:ok, %{"updated_at" => "2026-07-13T23:14:37Z", "games" => []}} =
               Client.live_games()
    end

    test "match_result/1 maps 404 to {:error, :not_found}" do
      configure_client()

      Req.Test.stub(Ddbm.Lolstats.Client, fn conn ->
        assert conn.request_path == "/api/matches/NA1_123/result"
        conn |> Plug.Conn.put_status(404) |> Req.Test.json(%{"detail" => "not ingested"})
      end)

      assert {:error, :not_found} = Client.match_result("NA1_123")
    end
  end
end
