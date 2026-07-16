defmodule Ddbm.Repo.Migrations.HardenRiotCutover do
  use Ecto.Migration

  def up do
    alter table(:matches) do
      add :riot_tracking_misses, :integer, null: false, default: 0
    end

    # Correct databases that ran the initial cutover before its deploy-time
    # backfills were hardened. Do not overwrite a watch policy an admin has
    # already begun configuring.
    execute("""
    WITH eligible AS (
      SELECT riot_accounts.id,
             ROW_NUMBER() OVER (ORDER BY riot_accounts.id) AS watch_rank
      FROM riot_accounts
      JOIN riot_links ON riot_links.id = riot_accounts.riot_link_id
      WHERE riot_links.enabled = 1 AND riot_accounts.privacy_hidden = 0
    )
    UPDATE riot_accounts
    SET auto_watch = 1
    WHERE id IN (SELECT id FROM eligible WHERE watch_rank <= 40)
      AND NOT EXISTS (SELECT 1 FROM riot_accounts WHERE auto_watch = 1)
    """)

    execute(route_backfill_sql("riot_accounts", "platform_id", "regional_route"))
    execute(route_backfill_sql("matches", "riot_platform_id", "riot_regional_route"))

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

    create index(:matches, [:auto_status, :riot_tracking_misses])
  end

  def down do
    drop index(:matches, [:auto_status, :riot_tracking_misses])

    alter table(:matches) do
      remove :riot_tracking_misses
    end
  end

  defp route_backfill_sql(table, platform_column, route_column) do
    """
    UPDATE #{table}
    SET #{route_column} = CASE UPPER(#{platform_column})
      WHEN 'NA1' THEN 'AMERICAS' WHEN 'BR1' THEN 'AMERICAS'
      WHEN 'LA1' THEN 'AMERICAS' WHEN 'LA2' THEN 'AMERICAS'
      WHEN 'KR' THEN 'ASIA' WHEN 'JP1' THEN 'ASIA'
      WHEN 'EUN1' THEN 'EUROPE' WHEN 'EUW1' THEN 'EUROPE'
      WHEN 'TR1' THEN 'EUROPE' WHEN 'RU' THEN 'EUROPE'
      WHEN 'OC1' THEN 'SEA' WHEN 'PH2' THEN 'SEA'
      WHEN 'SG2' THEN 'SEA' WHEN 'TH2' THEN 'SEA'
      WHEN 'TW2' THEN 'SEA' WHEN 'VN2' THEN 'SEA'
      ELSE #{route_column}
    END
    WHERE #{platform_column} IS NOT NULL
    """
  end
end
