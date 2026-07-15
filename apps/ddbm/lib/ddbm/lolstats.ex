defmodule Ddbm.Lolstats do
  @moduledoc """
  Discord ↔ Riot account links for the auto-betting feature.

  Links are admin-managed (see `DdbmWeb.AdminRiotLinksLive`): each maps one
  Discord user to a lolstats display name and the puuids of their Riot
  accounts. `Ddbm.Workers.RiotBettingWorker` uses `puuid_index/0` to recognize
  friends in the live game feed.
  """

  import Ecto.Query, warn: false

  alias Ddbm.Repo
  alias Ddbm.Lolstats.{Client, RiotLink}

  @doc "Lists all links, ordered by display name."
  def list_links do
    RiotLink
    |> order_by([l], asc: l.display_name)
    |> Repo.all()
  end

  @doc "Gets a link by id, raising if missing."
  def get_link!(id), do: Repo.get!(RiotLink, id)

  @doc "Gets a link by Discord user id (enabled or not), or nil."
  def get_link_by_discord_id(discord_user_id) do
    Repo.get_by(RiotLink, discord_user_id: to_string(discord_user_id))
  end

  @doc """
  Creates or updates the link for `:discord_user_id`. Accepts an atom-keyed map
  with `:discord_user_id`, `:display_name`, and optional `:puuids` (JSON
  string) / `:enabled`.
  """
  def upsert_link(attrs) do
    attrs = Map.update!(attrs, :discord_user_id, &to_string/1)

    case get_link_by_discord_id(attrs.discord_user_id) do
      nil -> %RiotLink{} |> RiotLink.changeset(attrs) |> Repo.insert()
      link -> link |> RiotLink.changeset(attrs) |> Repo.update()
    end
  end

  @doc "Deletes a link."
  def delete_link(%RiotLink{} = link), do: Repo.delete(link)

  @doc "Enables or disables a link (disabled links are ignored by the worker)."
  def set_enabled(%RiotLink{} = link, enabled) when is_boolean(enabled) do
    link |> RiotLink.changeset(%{enabled: enabled}) |> Repo.update()
  end

  @doc """
  Refreshes a link's puuids from the lolstats API (by display name). Returns
  `{:ok, link}` or `{:error, reason}`.
  """
  def sync_puuids(%RiotLink{} = link) do
    case Client.player_accounts(link.display_name) do
      {:ok, puuids} ->
        link |> RiotLink.changeset(%{puuids: Jason.encode!(puuids)}) |> Repo.update()

      {:error, reason} ->
        {:error, reason}
    end
  end

  @doc """
  Returns a `%{puuid => link}` map covering every puuid of every *enabled*
  link.
  """
  def puuid_index do
    RiotLink
    |> where([l], l.enabled == true)
    |> Repo.all()
    |> Enum.flat_map(fn link ->
      link |> RiotLink.puuid_list() |> Enum.map(&{&1, link})
    end)
    |> Map.new()
  end
end
