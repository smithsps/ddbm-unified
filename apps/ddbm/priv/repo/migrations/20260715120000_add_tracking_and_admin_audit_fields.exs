defmodule Ddbm.Repo.Migrations.AddTrackingAndAdminAuditFields do
  use Ecto.Migration

  def change do
    alter table(:riot_links) do
      add :privacy_hidden, :boolean, null: false, default: false
      add :last_synced_at, :utc_datetime
    end

    alter table(:ledger_entries) do
      add :actor_id, :string
      add :note, :string
    end
  end
end
