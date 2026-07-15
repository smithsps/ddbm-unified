defmodule Ddbm.Repo.Migrations.AddRiotFieldsToMatches do
  use Ecto.Migration

  def change do
    alter table(:matches) do
      add :auto, :boolean, null: false, default: false
      add :riot_game_id, :string
      add :riot_platform_id, :string
      add :riot_match_id, :string
      add :game_ended_at, :utc_datetime
      add :auto_status, :string
    end

    # One match per Riot game: the worker's idempotency guarantee.
    create unique_index(:matches, [:riot_game_id],
             where: "riot_game_id IS NOT NULL",
             name: :matches_riot_game_id_index
           )
  end
end
