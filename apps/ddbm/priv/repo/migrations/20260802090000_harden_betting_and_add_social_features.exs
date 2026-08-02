defmodule Ddbm.Repo.Migrations.HardenBettingAndAddSocialFeatures do
  use Ecto.Migration

  def up do
    economy_config = Application.get_env(:ddbm, Ddbm.Economy, [])
    house_match = Keyword.get(economy_config, :house_match_per_person, 100)
    payout_multiple = Keyword.get(economy_config, :max_payout_multiple, 5)

    unless is_integer(house_match) and house_match >= 0 and is_integer(payout_multiple) and
             payout_multiple >= 0 do
      raise "betting payout configuration must contain nonnegative integers"
    end

    alter table(:matches) do
      add :house_match_per_person, :integer
      add :max_payout_multiple, :integer
      add :discord_result_message_id, :string
    end

    execute """
    UPDATE matches
    SET house_match_per_person = #{house_match}, max_payout_multiple = #{payout_multiple}
    WHERE state IN ('open', 'locked')
    """

    create table(:betting_settlements) do
      add :match_id, references(:matches, on_delete: :delete_all), null: false
      add :outcome, :string, null: false
      add :winning_stakes, :integer, null: false
      add :losing_stakes, :integer, null: false
      add :pool_balance_before, :integer, null: false
      add :pool_delta, :integer, null: false
      add :pool_draw, :integer, null: false
      add :minted, :integer, null: false
      add :settled_at, :utc_datetime, null: false
      timestamps(type: :utc_datetime)
    end

    create unique_index(:betting_settlements, [:match_id])

    create table(:betting_notification_subscriptions) do
      add :guild_id, :string, null: false
      add :user_id, :string, null: false
      add :expires_at, :utc_datetime, null: false
      timestamps(type: :utc_datetime)
    end

    create unique_index(:betting_notification_subscriptions, [:guild_id, :user_id],
             name: :betting_notifications_guild_user_index
           )

    create index(:betting_notification_subscriptions, [:expires_at])

    create table(:betting_record_holders) do
      add :guild_id, :string, null: false
      add :record, :string, null: false
      add :user_id, :string, null: false
      add :metric, :integer, null: false
      add :details, :map, null: false, default: %{}
      timestamps(type: :utc_datetime)
    end

    create unique_index(:betting_record_holders, [:guild_id, :record])
  end

  def down do
    drop table(:betting_record_holders)
    drop table(:betting_notification_subscriptions)
    drop table(:betting_settlements)

    alter table(:matches) do
      remove :house_match_per_person
      remove :max_payout_multiple
      remove :discord_result_message_id
    end
  end
end
