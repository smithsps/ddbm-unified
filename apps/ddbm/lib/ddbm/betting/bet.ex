defmodule Ddbm.Betting.Bet do
  @moduledoc """
  A single user's stake on one side of a match. One bet per user per match
  (enforced by a unique index). `payout` is the winnings excluding the returned
  stake, populated on resolution.
  """

  use Ecto.Schema
  import Ecto.Changeset

  @sides ~w(win lose)
  @statuses ~w(active won lost refunded)

  @type t :: %__MODULE__{}

  schema "bets" do
    field :user_id, :string
    field :side, :string
    field :amount, :integer
    field :payout, :integer
    field :status, :string, default: "active"

    belongs_to :match, Ddbm.Betting.Match

    timestamps(type: :utc_datetime)
  end

  def sides, do: @sides
  def statuses, do: @statuses

  @doc false
  def create_changeset(bet, attrs) do
    bet
    |> cast(attrs, [:match_id, :user_id, :side, :amount, :status])
    |> validate_required([:match_id, :user_id, :side, :amount, :status])
    |> validate_inclusion(:side, @sides)
    |> validate_inclusion(:status, @statuses)
    |> validate_number(:amount, greater_than: 0)
    |> unique_constraint([:match_id, :user_id], name: :bets_match_id_user_id_index)
  end

  @doc false
  def amount_changeset(bet, attrs) do
    bet
    |> cast(attrs, [:amount])
    |> validate_required([:amount])
    |> validate_number(:amount, greater_than: 0)
  end

  @doc false
  def status_changeset(bet, attrs) do
    bet
    |> cast(attrs, [:status, :payout])
    |> validate_inclusion(:status, @statuses)
  end
end
