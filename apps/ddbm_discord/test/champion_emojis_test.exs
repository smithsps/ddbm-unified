defmodule DdbmDiscord.ChampionEmojisTest do
  use ExUnit.Case, async: false

  alias DdbmDiscord.ChampionEmojis

  test "mention/1 returns nil when the emoji integration is disabled" do
    assert ChampionEmojis.mention(64) == nil
    assert ChampionEmojis.mention(nil) == nil
  end

  test "league_logo/0 returns the cached application emoji" do
    previous_app_id = Application.get_env(:ddbm_discord, :app_id)
    previous_config = Application.get_env(:ddbm_discord, ChampionEmojis)
    Application.put_env(:ddbm_discord, :app_id, 999)
    Application.put_env(:ddbm_discord, ChampionEmojis, enabled: true)

    :persistent_term.put({ChampionEmojis, :cache}, %{
      app_id: 999,
      emojis: %{"leaguelogo" => 123},
      loaded: true,
      retry_at: 0,
      champion_retry_at: %{}
    })

    on_exit(fn ->
      :persistent_term.erase({ChampionEmojis, :cache})

      if previous_app_id,
        do: Application.put_env(:ddbm_discord, :app_id, previous_app_id),
        else: Application.delete_env(:ddbm_discord, :app_id)

      if previous_config,
        do: Application.put_env(:ddbm_discord, ChampionEmojis, previous_config),
        else: Application.delete_env(:ddbm_discord, ChampionEmojis)
    end)

    assert ChampionEmojis.league_logo() == "<:leaguelogo:123>"
  end
end
