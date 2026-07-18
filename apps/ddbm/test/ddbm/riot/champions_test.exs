defmodule Ddbm.Riot.ChampionsTest do
  use ExUnit.Case, async: false

  alias Ddbm.Riot.Champions

  test "build_mapping extracts integer ids and names" do
    body = %{
      "data" => %{
        "Aatrox" => %{"key" => "266", "name" => "Aatrox"},
        "Jinx" => %{"key" => "222", "name" => "Jinx"}
      }
    }

    assert Champions.build_mapping(["16.14.1"], body) == %{
             266 => %{name: "Aatrox", slug: "Aatrox"},
             222 => %{name: "Jinx", slug: "Jinx"}
           }
  end

  test "icon_url uses the cached version and champion slug" do
    :persistent_term.put({Champions, :cache}, %{
      mapping: %{64 => %{name: "Wukong", slug: "MonkeyKing"}},
      version: "14.15.1",
      fetched_at: System.system_time(:second),
      retry_at: 0
    })

    assert Champions.display_name(64) == "Wukong"

    assert Champions.icon_url(64) ==
             "https://ddragon.leagueoflegends.com/cdn/14.15.1/img/champion/MonkeyKing.png"

    :persistent_term.put({Champions, :cache}, %{
      mapping: %{},
      version: nil,
      fetched_at: 0,
      retry_at: 0
    })

    assert Champions.icon_url(64) == nil
  end

  test "disabled lookup falls back and nil stays nil" do
    assert Champions.display_name(64) == "Champion 64"
    assert Champions.display_name(nil) == nil
  end
end
