defmodule Ddbm.Repo.Migrations.CutOverToDirectRiotApi do
  use Ecto.Migration

  def up do
    create table(:riot_accounts) do
      add :riot_link_id, references(:riot_links, on_delete: :delete_all), null: false
      add :puuid, :string, null: false
      add :game_name, :string
      add :tag_line, :string
      add :platform_id, :string, null: false
      add :regional_route, :string, null: false
      add :auto_watch, :boolean, null: false, default: false
      add :privacy_hidden, :boolean, null: false, default: false
      add :spectator_status, :string, null: false, default: "unknown"
      add :last_checked_at, :utc_datetime
      add :next_poll_at, :utc_datetime
      add :last_live_game_id, :string
      add :last_error, :string

      timestamps(type: :utc_datetime)
    end

    create unique_index(:riot_accounts, [:puuid])
    create index(:riot_accounts, [:riot_link_id])
    create index(:riot_accounts, [:auto_watch, :next_poll_at])

    execute("""
    WITH flattened AS (
      SELECT riot_links.id AS riot_link_id,
             json_each.value AS puuid,
             riot_links.enabled,
             riot_links.privacy_hidden,
             SUM(CASE WHEN riot_links.enabled = 1 AND riot_links.privacy_hidden = 0 THEN 1 ELSE 0 END) OVER (
               ORDER BY riot_links.id, CAST(json_each.key AS INTEGER)
             ) AS eligible_watch_rank
      FROM riot_links, json_each(riot_links.puuids)
      WHERE json_valid(riot_links.puuids)
        AND json_each.type = 'text'
        AND json_each.value != ''
    )
    INSERT INTO riot_accounts
      (riot_link_id, puuid, platform_id, regional_route, auto_watch, privacy_hidden,
       spectator_status, inserted_at, updated_at)
    SELECT riot_link_id, puuid, 'NA1', 'AMERICAS',
           CASE WHEN enabled = 1 AND privacy_hidden = 0 AND eligible_watch_rank <= 40 THEN 1 ELSE 0 END,
           privacy_hidden, 'unknown', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
    FROM flattened
    WHERE 1 = 1
    ON CONFLICT(puuid) DO NOTHING
    """)

    alter table(:riot_links) do
      remove :puuids
      remove :privacy_hidden
      remove :last_synced_at
    end

    alter table(:matches) do
      add :subject_puuid, :string
      add :riot_regional_route, :string
      add :game_started_at, :utc_datetime
      add :next_riot_poll_at, :utc_datetime
      add :last_riot_poll_at, :utc_datetime
    end

    execute("""
    UPDATE matches
    SET riot_regional_route = CASE UPPER(riot_platform_id)
      WHEN 'NA1' THEN 'AMERICAS' WHEN 'BR1' THEN 'AMERICAS'
      WHEN 'LA1' THEN 'AMERICAS' WHEN 'LA2' THEN 'AMERICAS'
      WHEN 'KR' THEN 'ASIA' WHEN 'JP1' THEN 'ASIA'
      WHEN 'EUN1' THEN 'EUROPE' WHEN 'EUW1' THEN 'EUROPE'
      WHEN 'TR1' THEN 'EUROPE' WHEN 'RU' THEN 'EUROPE'
      WHEN 'OC1' THEN 'SEA' WHEN 'PH2' THEN 'SEA'
      WHEN 'SG2' THEN 'SEA' WHEN 'TH2' THEN 'SEA'
      WHEN 'TW2' THEN 'SEA' WHEN 'VN2' THEN 'SEA'
      ELSE NULL
    END
    WHERE riot_match_id IS NOT NULL
    """)

    execute("""
    UPDATE matches
    SET subject_puuid = (
      SELECT riot_accounts.puuid
      FROM riot_accounts
      JOIN riot_links ON riot_links.id = riot_accounts.riot_link_id
      WHERE riot_links.discord_user_id = matches.subject_discord_id
      ORDER BY riot_accounts.id
      LIMIT 1
    )
    WHERE riot_match_id IS NOT NULL AND subject_puuid IS NULL
    """)

    create index(:matches, [:auto_status, :next_riot_poll_at])
  end

  def down do
    alter table(:matches) do
      remove :subject_puuid
      remove :riot_regional_route
      remove :game_started_at
      remove :next_riot_poll_at
      remove :last_riot_poll_at
    end

    alter table(:riot_links) do
      add :puuids, :string, null: false, default: "[]"
      add :privacy_hidden, :boolean, null: false, default: false
      add :last_synced_at, :utc_datetime
    end

    drop table(:riot_accounts)
  end
end
