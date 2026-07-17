defmodule Ddbm.Repo.Migrations.AddChampionToMatchSubjects do
  use Ecto.Migration

  def change do
    alter table(:match_subjects) do
      add :champion_id, :integer
    end
  end
end
