defmodule Ddbm.Repo.Migrations.CreateLedgerEntries do
  use Ecto.Migration

  def change do
    create table(:ledger_entries) do
      add :user_id, :string, null: false
      add :amount, :integer, null: false
      add :reason, :string, null: false
      add :ref_id, :string

      timestamps(type: :utc_datetime, updated_at: false)
    end

    create index(:ledger_entries, [:user_id])

    create unique_index(:ledger_entries, [:user_id, :reason, :ref_id],
             name: :ledger_entries_user_id_reason_ref_id_index
           )
  end
end
