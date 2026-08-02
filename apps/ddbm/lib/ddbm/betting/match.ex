defmodule Ddbm.Betting.Match do
  @moduledoc """
  A wager the community bets on.

  State machine: `open -> locked -> resolved`, with `canceled` reachable from
  any pre-resolved state. A "pending confirmation" resolution is represented as
  `state: "locked"` with `outcome` and `resolved_by` set but `confirmed_by` nil
  (used when the resolver has a stake and needs a second party to confirm).
  """

  use Ecto.Schema
  import Ecto.Changeset

  @states ~w(open locked resolved canceled)
  @outcomes ~w(win lose)
  @auto_statuses ~w(searching watching awaiting_result abandoned)
  @types ~w(league prop)

  @type t :: %__MODULE__{}

  schema "matches" do
    field :guild_id, :string
    field :title, :string
    field :subject_discord_id, :string
    field :created_by, :string
    field :state, :string, default: "open"
    field :outcome, :string
    field :locks_at, :utc_datetime
    field :resolved_by, :string
    field :confirmed_by, :string
    field :discord_message_id, :string
    field :discord_thread_id, :string
    field :discord_result_message_id, :string
    field :house_match_per_person, :integer
    field :max_payout_multiple, :integer

    # Riot auto-betting fields (nil/false for manual matches).
    field :auto, :boolean, default: false
    field :riot_game_id, :string
    field :riot_platform_id, :string
    field :riot_match_id, :string
    field :subject_puuid, :string
    field :riot_regional_route, :string
    field :game_started_at, :utc_datetime
    field :game_ended_at, :utc_datetime
    field :next_riot_poll_at, :utc_datetime
    field :last_riot_poll_at, :utc_datetime
    field :riot_tracking_misses, :integer, default: 0
    field :riot_participants, {:array, :map}
    field :auto_status, :string
    field :type, :string, default: "prop"
    field :option_win_label, :string
    field :option_lose_label, :string
    field :streak_outcome, :string
    field :streak_count, :integer, default: 0
    field :streak_multiplier_bps, :integer, default: 1000

    has_many :bets, Ddbm.Betting.Bet
    has_many :subjects, Ddbm.Betting.MatchSubject
    has_one :settlement, Ddbm.Betting.Settlement

    timestamps(type: :utc_datetime)
  end

  def states, do: @states
  def outcomes, do: @outcomes
  def auto_statuses, do: @auto_statuses
  def types, do: @types

  @doc false
  def create_changeset(match, attrs) do
    match
    |> cast(attrs, [
      :guild_id,
      :title,
      :subject_discord_id,
      :created_by,
      :state,
      :locks_at,
      :auto,
      :riot_game_id,
      :riot_platform_id,
      :riot_match_id,
      :subject_puuid,
      :riot_regional_route,
      :game_started_at,
      :next_riot_poll_at,
      :riot_participants,
      :auto_status,
      :type,
      :option_win_label,
      :option_lose_label,
      :streak_outcome,
      :streak_count,
      :streak_multiplier_bps,
      :house_match_per_person,
      :max_payout_multiple
    ])
    |> validate_required([
      :guild_id,
      :title,
      :created_by,
      :state,
      :locks_at,
      :house_match_per_person,
      :max_payout_multiple
    ])
    |> validate_inclusion(:state, @states)
    |> validate_inclusion(:auto_status, @auto_statuses)
    |> validate_inclusion(:type, @types)
    |> validate_length(:option_win_label, min: 1, max: 20)
    |> validate_length(:option_lose_label, min: 1, max: 20)
    |> validate_number(:house_match_per_person, greater_than_or_equal_to: 0)
    |> validate_number(:max_payout_multiple, greater_than_or_equal_to: 0)
    |> unique_constraint(:riot_game_id, name: :matches_riot_game_id_index)
  end

  @doc false
  def auto_status_changeset(match, attrs) do
    match
    |> cast(attrs, [
      :auto_status,
      :game_ended_at,
      :next_riot_poll_at,
      :last_riot_poll_at,
      :riot_tracking_misses
    ])
    |> validate_inclusion(:auto_status, @auto_statuses)
  end

  @doc false
  def riot_correlation_changeset(match, attrs) do
    match
    |> cast(attrs, [
      :riot_game_id,
      :riot_platform_id,
      :riot_match_id,
      :subject_puuid,
      :riot_regional_route,
      :game_started_at,
      :game_ended_at,
      :next_riot_poll_at,
      :last_riot_poll_at,
      :auto_status
    ])
    |> validate_required([
      :riot_game_id,
      :riot_platform_id,
      :riot_match_id,
      :subject_puuid,
      :riot_regional_route,
      :game_ended_at,
      :auto_status
    ])
    |> validate_inclusion(:auto_status, @auto_statuses)
    |> unique_constraint(:riot_game_id, name: :matches_riot_game_id_index)
  end

  @doc false
  def state_changeset(match, attrs) do
    match
    |> cast(attrs, [:state, :outcome, :resolved_by, :confirmed_by])
    |> validate_inclusion(:state, @states)
    |> validate_inclusion(:outcome, @outcomes)
  end

  @doc false
  def discord_changeset(match, attrs) do
    cast(match, attrs, [:discord_message_id, :discord_thread_id, :discord_result_message_id])
  end
end
