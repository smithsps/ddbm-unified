defmodule Ddbm.Riot.RiotAccount do
  use Ecto.Schema
  import Ecto.Changeset

  @platforms ~w(NA1 BR1 LA1 LA2 KR JP1 EUN1 EUW1 TR1 RU OC1 PH2 SG2 TH2 TW2 VN2)
  @routes ~w(AMERICAS ASIA EUROPE SEA)
  @statuses ~w(unknown live idle hidden error)

  schema "riot_accounts" do
    field :puuid, :string
    field :game_name, :string
    field :tag_line, :string
    field :platform_id, :string
    field :regional_route, :string
    field :auto_watch, :boolean, default: false
    field :privacy_hidden, :boolean, default: false
    field :spectator_status, :string, default: "unknown"
    field :last_checked_at, :utc_datetime
    field :next_poll_at, :utc_datetime
    field :last_live_game_id, :string
    field :last_error, :string

    belongs_to :riot_link, Ddbm.Riot.RiotLink
    timestamps(type: :utc_datetime)
  end

  def platforms, do: @platforms

  def changeset(account, attrs) do
    account
    |> cast(attrs, [
      :riot_link_id,
      :puuid,
      :game_name,
      :tag_line,
      :platform_id,
      :regional_route,
      :auto_watch,
      :privacy_hidden,
      :spectator_status,
      :last_checked_at,
      :next_poll_at,
      :last_live_game_id,
      :last_error
    ])
    |> validate_required([:riot_link_id, :puuid, :platform_id, :regional_route])
    |> validate_inclusion(:platform_id, @platforms)
    |> validate_inclusion(:regional_route, @routes)
    |> validate_inclusion(:spectator_status, @statuses)
    |> unique_constraint(:puuid)
    |> foreign_key_constraint(:riot_link_id)
  end
end
