defmodule Ddbm.Betting.Settlement do
  use Ecto.Schema
  import Ecto.Changeset

  schema "betting_settlements" do
    field :outcome, :string
    field :winning_stakes, :integer
    field :losing_stakes, :integer
    field :pool_balance_before, :integer
    field :pool_delta, :integer
    field :pool_draw, :integer
    field :minted, :integer
    field :settled_at, :utc_datetime
    belongs_to :match, Ddbm.Betting.Match
    timestamps(type: :utc_datetime)
  end

  def changeset(settlement, attrs) do
    settlement
    |> cast(
      attrs,
      ~w(match_id outcome winning_stakes losing_stakes pool_balance_before pool_delta pool_draw minted settled_at)a
    )
    |> validate_required(
      ~w(match_id outcome winning_stakes losing_stakes pool_balance_before pool_delta pool_draw minted settled_at)a
    )
    |> validate_inclusion(:outcome, ~w(win lose))
    |> validate_number(:winning_stakes, greater_than_or_equal_to: 0)
    |> validate_number(:losing_stakes, greater_than_or_equal_to: 0)
    |> validate_number(:pool_balance_before, greater_than_or_equal_to: 0)
    |> validate_number(:pool_draw, greater_than_or_equal_to: 0)
    |> validate_number(:minted, greater_than_or_equal_to: 0)
    |> unique_constraint(:match_id)
  end
end
