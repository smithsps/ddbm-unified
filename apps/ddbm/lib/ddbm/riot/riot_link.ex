defmodule Ddbm.Riot.RiotLink do
  use Ecto.Schema
  import Ecto.Changeset

  schema "riot_links" do
    field :discord_user_id, :string
    field :display_name, :string
    field :enabled, :boolean, default: true

    has_many :accounts, Ddbm.Riot.RiotAccount, on_replace: :delete
    timestamps(type: :utc_datetime)
  end

  def changeset(link, attrs) do
    link
    |> cast(attrs, [:discord_user_id, :display_name, :enabled])
    |> validate_required([:discord_user_id, :display_name])
    |> unique_constraint(:discord_user_id)
    |> unique_constraint(:display_name)
  end
end
