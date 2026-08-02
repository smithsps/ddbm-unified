defmodule Ddbm.Repo.Migrations.TrackReconciledBettingRecordRoles do
  use Ecto.Migration

  def change do
    alter table(:betting_record_holders) do
      # The computed holder and the member who currently has the Discord role
      # are intentionally separate. This makes a failed role transfer
      # restart-safe without delaying record calculation or match settlement.
      add :discord_role_user_id, :string
    end
  end
end
