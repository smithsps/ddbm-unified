defmodule Ddbm.Betting.RecordHolder do
  use Ecto.Schema
  import Ecto.Changeset

  schema "betting_record_holders" do
    field :guild_id, :string
    field :record, :string
    field :user_id, :string
    field :discord_role_user_id, :string
    field :active, :boolean, default: true
    field :metric, :integer
    field :details, :map, default: %{}
    timestamps(type: :utc_datetime)
  end

  def changeset(holder, attrs) do
    holder
    |> cast(attrs, [
      :guild_id,
      :record,
      :user_id,
      :discord_role_user_id,
      :active,
      :metric,
      :details
    ])
    |> validate_required([:guild_id, :record, :user_id, :metric])
    |> validate_inclusion(:record, ~w(oracle hot_hand high_roller))
    |> unique_constraint([:guild_id, :record])
  end
end
