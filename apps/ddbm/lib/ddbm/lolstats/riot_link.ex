defmodule Ddbm.Lolstats.RiotLink do
  @moduledoc """
  Admin-managed link between a Discord user and their Riot accounts (puuids),
  used by the auto-betting worker to spot friends in live League games.

  `puuids` is stored as a JSON-encoded list of strings (SQLite has no array
  type); use `puuid_list/1` to read it.
  """

  use Ecto.Schema
  import Ecto.Changeset

  @type t :: %__MODULE__{}

  schema "riot_links" do
    field :discord_user_id, :string
    field :display_name, :string
    field :puuids, :string, default: "[]"
    field :enabled, :boolean, default: true

    timestamps(type: :utc_datetime)
  end

  @doc false
  def changeset(link, attrs) do
    link
    |> cast(attrs, [:discord_user_id, :display_name, :puuids, :enabled])
    |> validate_required([:discord_user_id, :display_name])
    |> unique_constraint(:discord_user_id)
    |> unique_constraint(:display_name)
  end

  @doc "Returns the decoded puuid list, or [] when empty/undecodable."
  @spec puuid_list(t()) :: [String.t()]
  def puuid_list(%__MODULE__{puuids: nil}), do: []

  def puuid_list(%__MODULE__{puuids: json}) do
    case Jason.decode(json) do
      {:ok, list} when is_list(list) -> Enum.filter(list, &is_binary/1)
      _ -> []
    end
  end
end
