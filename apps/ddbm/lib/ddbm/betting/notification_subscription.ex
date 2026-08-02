defmodule Ddbm.Betting.NotificationSubscription do
  use Ecto.Schema
  import Ecto.Changeset

  schema "betting_notification_subscriptions" do
    field :guild_id, :string
    field :user_id, :string
    field :expires_at, :utc_datetime
    timestamps(type: :utc_datetime)
  end

  def changeset(subscription, attrs) do
    subscription
    |> cast(attrs, [:guild_id, :user_id, :expires_at])
    |> validate_required([:guild_id, :user_id, :expires_at])
    |> validate_length(:guild_id, min: 1)
    |> validate_length(:user_id, min: 1)
    |> unique_constraint([:guild_id, :user_id], name: :betting_notifications_guild_user_index)
  end
end
