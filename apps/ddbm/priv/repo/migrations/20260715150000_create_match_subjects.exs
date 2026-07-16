defmodule Ddbm.Repo.Migrations.CreateMatchSubjects do
  use Ecto.Migration

  def change do
    create table(:match_subjects) do
      add :match_id, references(:matches, on_delete: :delete_all), null: false
      add :discord_user_id, :string, null: false
      add :puuid, :string
      add :display_name, :string, null: false
      add :platform_id, :string
      add :team_id, :integer

      timestamps(type: :utc_datetime)
    end

    create index(:match_subjects, [:match_id])
    create unique_index(:match_subjects, [:match_id, :discord_user_id])
    create unique_index(:match_subjects, [:match_id, :puuid], where: "puuid IS NOT NULL")
  end
end
