defmodule Ddbm.Riot do
  import Ecto.Query, warn: false

  alias Ddbm.Repo
  alias Ddbm.Riot.{Client, Config, RiotAccount, RiotLink}

  @routes %{
    "NA1" => "AMERICAS",
    "BR1" => "AMERICAS",
    "LA1" => "AMERICAS",
    "LA2" => "AMERICAS",
    "KR" => "ASIA",
    "JP1" => "ASIA",
    "EUN1" => "EUROPE",
    "EUW1" => "EUROPE",
    "TR1" => "EUROPE",
    "RU" => "EUROPE",
    "OC1" => "SEA",
    "PH2" => "SEA",
    "SG2" => "SEA",
    "TH2" => "SEA",
    "TW2" => "SEA",
    "VN2" => "SEA"
  }

  def integration_available?, do: Client.configured?()
  def regional_route(platform), do: Map.get(@routes, String.upcase(to_string(platform)))
  def watch_limit, do: min(Application.get_env(:ddbm, :riot_auto_watch_limit, 40), 40)

  def list_links do
    RiotLink |> order_by([l], asc: l.display_name) |> preload(:accounts) |> Repo.all()
  end

  def get_link!(id), do: RiotLink |> Repo.get!(id) |> Repo.preload(:accounts)

  def get_link_by_discord_id(id),
    do: RiotLink |> Repo.get_by(discord_user_id: to_string(id)) |> preload_one()

  def get_account!(id), do: RiotAccount |> Repo.get!(id) |> Repo.preload(:riot_link)

  def upsert_link(attrs) do
    attrs = Map.update!(attrs, :discord_user_id, &to_string/1)

    case Repo.get_by(RiotLink, discord_user_id: attrs.discord_user_id) do
      nil -> %RiotLink{} |> RiotLink.changeset(attrs) |> Repo.insert()
      link -> link |> RiotLink.changeset(attrs) |> Repo.update()
    end
  end

  def rename_link(%RiotLink{} = link, display_name) do
    link
    |> RiotLink.changeset(%{display_name: String.trim(display_name)})
    |> Repo.update()
  end

  def delete_link(link), do: Repo.delete(link)

  def set_link_enabled(%RiotLink{} = link, true) do
    if link.enabled do
      {:ok, link}
    else
      account_count =
        Repo.aggregate(
          from(a in RiotAccount, where: a.riot_link_id == ^link.id and a.auto_watch),
          :count
        )

      if watched_count() + account_count > watch_limit(),
        do: {:error, :watch_limit},
        else: update_link(link, true)
    end
  end

  def set_link_enabled(%RiotLink{} = link, false), do: update_link(link, false)

  def add_account_by_riot_id(%RiotLink{} = link, game_name, tag_line, platform) do
    platform = String.upcase(String.trim(platform))

    with route when is_binary(route) <- regional_route(platform),
         {:ok, account} <-
           Client.account_by_riot_id(String.trim(game_name), String.trim(tag_line), route) do
      create_account(link, Map.merge(account, %{platform_id: platform, regional_route: route}))
    else
      nil -> {:error, :unsupported_platform}
      error -> error
    end
  end

  def verify_and_upsert_link(link_attrs, game_name, tag_line, platform) do
    platform = String.upcase(String.trim(platform))

    with route when is_binary(route) <- regional_route(platform),
         {:ok, canonical} <-
           Client.account_by_riot_id(String.trim(game_name), String.trim(tag_line), route) do
      Repo.transaction(fn ->
        link =
          case upsert_link(link_attrs) do
            {:ok, value} -> value
            {:error, reason} -> Repo.rollback(reason)
          end

        case create_account(
               link,
               Map.merge(canonical, %{platform_id: platform, regional_route: route})
             ) do
          {:ok, account} -> {Repo.preload(link, :accounts, force: true), account}
          {:error, reason} -> Repo.rollback(reason)
        end
      end)
    else
      nil -> {:error, :unsupported_platform}
      error -> error
    end
  end

  def create_account(%RiotLink{} = link, attrs) do
    %RiotAccount{}
    |> RiotAccount.changeset(Map.put(attrs, :riot_link_id, link.id))
    |> Repo.insert()
  end

  def refresh_account(%RiotAccount{} = account) do
    with {:ok, canonical} <- Client.account_by_puuid(account.puuid, account.regional_route) do
      account
      |> RiotAccount.changeset(Map.put(canonical, :last_error, nil))
      |> Repo.update()
    end
  end

  def refresh_all_accounts do
    RiotAccount
    |> order_by([a], asc: a.id)
    |> Repo.all()
    |> Enum.reduce_while(:ok, fn account, :ok ->
      case refresh_account(account) do
        {:ok, _account} ->
          {:cont, :ok}

        {:error, {:rate_limited, milliseconds}} ->
          {:halt, {:rate_limited, milliseconds}}

        {:error, :not_found} ->
          record_refresh_error(account, "Riot account no longer exists (deleted/transferred)")
          {:cont, :ok}

        {:error, reason} ->
          record_refresh_error(account, inspect(reason))
          {:cont, :ok}
      end
    end)
  end

  @doc "Corrects an account's League platform and its derived regional route."
  def set_account_platform(%RiotAccount{} = account, platform) do
    platform = platform |> to_string() |> String.trim() |> String.upcase()

    case regional_route(platform) do
      nil ->
        {:error, :unsupported_platform}

      route ->
        account
        |> RiotAccount.changeset(%{platform_id: platform, regional_route: route})
        |> Repo.update()
    end
  end

  def delete_account(account), do: Repo.delete(account)

  def set_privacy_hidden(%RiotAccount{} = account, true) do
    account |> RiotAccount.changeset(%{privacy_hidden: true, auto_watch: false}) |> Repo.update()
  end

  def set_privacy_hidden(%RiotAccount{} = account, false),
    do: account |> RiotAccount.changeset(%{privacy_hidden: false}) |> Repo.update()

  def set_auto_watch(%RiotAccount{privacy_hidden: true}, true), do: {:error, :privacy_hidden}

  def set_auto_watch(%RiotAccount{} = account, true) do
    account = Repo.preload(account, :riot_link)
    effective_add = if account.riot_link.enabled and not account.auto_watch, do: 1, else: 0

    if watched_count() + effective_add > watch_limit(),
      do: {:error, :watch_limit},
      else: update_watch(account, true)
  end

  def set_auto_watch(%RiotAccount{} = account, false), do: update_watch(account, false)

  def watch_all_eligible do
    available = watch_limit() - watched_count()

    accounts =
      Repo.all(
        from a in RiotAccount,
          join: l in assoc(a, :riot_link),
          where: l.enabled and not a.auto_watch and not a.privacy_hidden,
          order_by: [asc: a.id],
          limit: ^max(available, 0)
      )

    Repo.update_all(from(a in RiotAccount, where: a.id in ^Enum.map(accounts, & &1.id)),
      set: [auto_watch: true]
    )
  end

  def watched_count do
    Repo.aggregate(
      from(a in RiotAccount, join: l in assoc(a, :riot_link), where: l.enabled and a.auto_watch),
      :count
    )
  end

  def due_watched_accounts(now \\ DateTime.utc_now()) do
    RiotAccount
    |> join(:inner, [a], l in assoc(a, :riot_link))
    |> where([a, l], l.enabled and a.auto_watch and not a.privacy_hidden)
    |> where([a], is_nil(a.next_poll_at) or a.next_poll_at <= ^now)
    |> order_by([a], asc_nulls_first: a.next_poll_at, asc: a.id)
    |> preload([:riot_link])
    |> Repo.all()
  end

  def accounts_for_subject(discord_id) do
    RiotAccount
    |> join(:inner, [a], l in assoc(a, :riot_link))
    |> where([a, l], l.discord_user_id == ^to_string(discord_id) and l.enabled)
    |> Repo.all()
  end

  def record_poll(account, attrs) do
    account
    |> RiotAccount.changeset(
      Map.merge(
        %{
          last_checked_at: now(),
          next_poll_at: DateTime.add(now(), Config.discovery_poll_seconds(), :second)
        },
        attrs
      )
    )
    |> Repo.update()
  end

  def defer_account(account, milliseconds),
    do:
      account
      |> RiotAccount.changeset(%{
        next_poll_at: DateTime.add(now(), max(div(milliseconds, 1_000), 1), :second)
      })
      |> Repo.update()

  defp update_link(link, enabled),
    do: link |> RiotLink.changeset(%{enabled: enabled}) |> Repo.update()

  defp update_watch(account, enabled),
    do: account |> RiotAccount.changeset(%{auto_watch: enabled}) |> Repo.update()

  defp record_refresh_error(account, message) do
    account
    |> RiotAccount.changeset(%{last_error: message})
    |> Repo.update()
  end

  defp preload_one(nil), do: nil
  defp preload_one(link), do: Repo.preload(link, :accounts)
  defp now, do: DateTime.utc_now() |> DateTime.truncate(:second)
end
