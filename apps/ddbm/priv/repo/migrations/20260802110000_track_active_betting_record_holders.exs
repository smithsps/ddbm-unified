defmodule Ddbm.Repo.Migrations.TrackActiveBettingRecordHolders do
  use Ecto.Migration

  def change do
    alter table(:betting_record_holders) do
      # An inactive row retains the last assigned Discord member so role
      # removal remains restart-safe when nobody currently meets a minimum.
      add :active, :boolean, null: false, default: true
    end
  end
end
