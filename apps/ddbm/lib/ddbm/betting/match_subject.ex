defmodule Ddbm.Betting.MatchSubject do
  @moduledoc "A tracked community member represented by a shared game market."

  use Ecto.Schema
  import Ecto.Changeset

  schema "match_subjects" do
    field :discord_user_id, :string
    field :puuid, :string
    field :display_name, :string
    field :platform_id, :string
    field :team_id, :integer
    field :champion_id, :integer

    belongs_to :match, Ddbm.Betting.Match
    timestamps(type: :utc_datetime)
  end

  def create_changeset(subject, attrs) do
    subject
    |> cast(attrs, [
      :match_id,
      :discord_user_id,
      :puuid,
      :display_name,
      :platform_id,
      :team_id,
      :champion_id
    ])
    |> validate_required([:match_id, :discord_user_id, :display_name])
    |> unique_constraint([:match_id, :discord_user_id])
    |> unique_constraint([:match_id, :puuid])
    |> foreign_key_constraint(:match_id)
  end
end
