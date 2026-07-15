defmodule Ddbm.Repo.Migrations.CreateRiotLinks do
  use Ecto.Migration

  def change do
    create table(:riot_links) do
      add :discord_user_id, :string, null: false
      add :display_name, :string, null: false
      add :puuids, :string, null: false, default: "[]"
      add :enabled, :boolean, null: false, default: true

      timestamps(type: :utc_datetime)
    end

    create unique_index(:riot_links, [:discord_user_id])
    create unique_index(:riot_links, [:display_name])
  end
end
