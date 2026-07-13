defmodule Ddbm.Repo.Migrations.CreateMatchesAndBets do
  use Ecto.Migration

  def change do
    create table(:matches) do
      add :guild_id, :string, null: false
      add :title, :string, null: false
      add :subject_discord_id, :string
      add :created_by, :string, null: false
      add :state, :string, null: false, default: "open"
      add :outcome, :string
      add :locks_at, :utc_datetime, null: false
      add :resolved_by, :string
      add :confirmed_by, :string
      add :discord_message_id, :string
      add :discord_thread_id, :string

      timestamps(type: :utc_datetime)
    end

    create index(:matches, [:guild_id])
    create index(:matches, [:created_by])
    create index(:matches, [:state])

    create table(:bets) do
      add :match_id, references(:matches, on_delete: :delete_all), null: false
      add :user_id, :string, null: false
      add :side, :string, null: false
      add :amount, :integer, null: false
      add :payout, :integer
      add :status, :string, null: false, default: "active"

      timestamps(type: :utc_datetime)
    end

    create index(:bets, [:match_id])
    create index(:bets, [:user_id])
    create unique_index(:bets, [:match_id, :user_id], name: :bets_match_id_user_id_index)
  end
end
