defmodule Ddbm.RiotCutoverMigrationTestRepo do
  use Ecto.Repo, otp_app: :ddbm, adapter: Ecto.Adapters.SQLite3
end

defmodule Ddbm.RiotCutoverMigrationTest do
  use ExUnit.Case, async: false

  alias Ddbm.RiotCutoverMigrationTestRepo, as: MigrationRepo

  test "legacy links and matches are usable immediately after the cutover" do
    path =
      Path.join(System.tmp_dir!(), "ddbm-riot-cutover-#{System.unique_integer([:positive])}.db")

    on_exit(fn -> File.rm(path) end)

    {:ok, repo} = MigrationRepo.start_link(database: path, pool_size: 1)
    migrations = Application.app_dir(:ddbm, "priv/repo/migrations")
    Ecto.Migrator.run(MigrationRepo, migrations, :up, to: 20_260_715_120_000)

    query!("""
    INSERT INTO riot_links
      (discord_user_id, display_name, puuids, enabled, privacy_hidden, inserted_at, updated_at)
    VALUES
      ('subject', 'Subject', '["p-first","p-second"]', 1, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
      ('hidden', 'Hidden', '["p-hidden"]', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
    """)

    query!("""
    INSERT INTO matches
      (guild_id, title, subject_discord_id, created_by, state, locks_at,
       auto, riot_game_id, riot_platform_id, riot_match_id, auto_status,
       inserted_at, updated_at)
    VALUES
      ('guild', 'Legacy', 'subject', 'system', 'locked', CURRENT_TIMESTAMP,
       1, '123', 'EUW1', 'EUW1_123', 'awaiting_result',
       CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
    """)

    Ecto.Migrator.run(MigrationRepo, migrations, :up, all: true)

    assert %{rows: [["p-first", "NA1", "AMERICAS", 1, 0]]} =
             query!("""
             SELECT puuid, platform_id, regional_route, auto_watch, privacy_hidden
             FROM riot_accounts WHERE puuid = 'p-first'
             """)

    assert %{rows: [["p-hidden", 0, 1]]} =
             query!("""
             SELECT puuid, auto_watch, privacy_hidden
             FROM riot_accounts WHERE puuid = 'p-hidden'
             """)

    assert %{rows: [["p-first", "EUROPE", 0]]} =
             query!("""
             SELECT subject_puuid, riot_regional_route, riot_tracking_misses
             FROM matches WHERE riot_match_id = 'EUW1_123'
             """)

    query!("DELETE FROM riot_links WHERE discord_user_id = 'subject'")
    assert %{rows: [[0]]} = query!("SELECT COUNT(*) FROM riot_accounts WHERE puuid = 'p-first'")

    GenServer.stop(repo)
  end

  defp query!(sql), do: Ecto.Adapters.SQL.query!(MigrationRepo, sql, [])
end
