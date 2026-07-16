defmodule Ddbm.Economy.LedgerEntry do
  @moduledoc """
  A single, immutable movement of coins for a user.

  The balance of a user is the `sum(amount)` of their entries. Amounts are
  signed and nonzero: credits are positive, debits negative.

  The unique index on `(user_id, reason, ref_id)` is the economy's idempotency
  guarantee — e.g. one `daily_claim` per user per economy-day, one
  `stream_reward` per session, one `bet_payout`/`bet_refund` per bet.
  """

  use Ecto.Schema
  import Ecto.Changeset

  @reasons ~w(starting_grant daily_claim stream_reward bet_stake bet_payout bet_refund admin_adjust pool_deposit pool_withdrawal)

  @type t :: %__MODULE__{}

  schema "ledger_entries" do
    field :user_id, :string
    field :amount, :integer
    field :reason, :string
    field :ref_id, :string
    field :actor_id, :string
    field :note, :string

    timestamps(type: :utc_datetime, updated_at: false)
  end

  @doc "The set of valid `reason` values."
  def reasons, do: @reasons

  @doc false
  def changeset(entry, attrs) do
    entry
    |> cast(attrs, [:user_id, :amount, :reason, :ref_id, :actor_id, :note])
    |> validate_required([:user_id, :amount, :reason])
    |> validate_inclusion(:reason, @reasons)
    |> validate_amount_nonzero()
    |> validate_length(:note, max: 500)
    |> unique_constraint([:user_id, :reason, :ref_id],
      name: :ledger_entries_user_id_reason_ref_id_index
    )
  end

  defp validate_amount_nonzero(changeset) do
    case get_field(changeset, :amount) do
      0 -> add_error(changeset, :amount, "must be nonzero")
      _ -> changeset
    end
  end
end
