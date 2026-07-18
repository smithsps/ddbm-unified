defmodule DdbmDiscord.ChampionEmojisTest do
  use ExUnit.Case, async: false

  alias DdbmDiscord.ChampionEmojis

  test "mention/1 returns nil when the emoji integration is disabled" do
    assert ChampionEmojis.mention(64) == nil
    assert ChampionEmojis.mention(nil) == nil
  end
end
