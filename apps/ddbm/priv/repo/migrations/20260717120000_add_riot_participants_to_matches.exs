defmodule Ddbm.Repo.Migrations.AddRiotParticipantsToMatches do
  use Ecto.Migration

  def change do
    alter table(:matches) do
      add :riot_participants, :map
    end
  end
end
