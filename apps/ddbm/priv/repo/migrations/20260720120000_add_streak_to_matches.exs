defmodule Ddbm.Repo.Migrations.AddStreakToMatches do
  use Ecto.Migration

  def change do
    alter table(:matches) do
      add :streak_outcome, :string
      add :streak_count, :integer, null: false, default: 0
      add :streak_multiplier_bps, :integer, null: false, default: 1000
    end
  end
end
