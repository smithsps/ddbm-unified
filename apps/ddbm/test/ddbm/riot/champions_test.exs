defmodule Ddbm.Riot.ChampionsTest do
  use ExUnit.Case, async: true

  alias Ddbm.Riot.Champions

  test "build_mapping extracts integer ids and names" do
    body = %{
      "data" => %{
        "Aatrox" => %{"key" => "266", "name" => "Aatrox"},
        "Jinx" => %{"key" => "222", "name" => "Jinx"}
      }
    }

    assert Champions.build_mapping(["16.14.1"], body) == %{266 => "Aatrox", 222 => "Jinx"}
  end

  test "disabled lookup falls back and nil stays nil" do
    assert Champions.display_name(64) == "Champion 64"
    assert Champions.display_name(nil) == nil
  end
end
