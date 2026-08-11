defmodule DdbmDiscord.ChampionEmojis do
  @moduledoc "Resolves champion icons to lazily-created Discord application emojis."

  alias Ddbm.Riot.Champions
  alias DdbmDiscord.BoundedCall
  alias Nostrum.Api

  @cache_key {__MODULE__, :cache}
  @retry_seconds 5 * 60

  @spec mention(term()) :: String.t() | nil
  def mention(champion_id) do
    config = Application.get_env(:ddbm_discord, __MODULE__, [])
    app_id = Application.get_env(:ddbm_discord, :app_id)

    if Keyword.get(config, :enabled, true) and is_integer(app_id) do
      mention_enabled(champion_id, app_id)
    end
  rescue
    _ -> nil
  catch
    _, _ -> nil
  end

  @spec league_logo() :: String.t() | nil
  def league_logo do
    config = Application.get_env(:ddbm_discord, __MODULE__, [])
    app_id = Application.get_env(:ddbm_discord, :app_id)

    if Keyword.get(config, :enabled, true) and is_integer(app_id) do
      league_logo_enabled(app_id)
    end
  rescue
    _ -> nil
  catch
    _, _ -> nil
  end

  defp mention_enabled(champion_id, app_id) do
    with slug when is_binary(slug) <- Champions.slug(champion_id),
         name when name != "" <- sanitize(slug),
         {:ok, id} <- emoji_id(name, champion_id, app_id) do
      "<:#{name}:#{id}>"
    else
      _ -> nil
    end
  end

  defp league_logo_enabled(app_id) do
    name = "leaguelogo"
    now = System.system_time(:second)
    cache = cache(app_id, now)

    case Map.get(cache.emojis, name) do
      nil ->
        with {:ok, id} <- maybe_create_league_logo(cache, name, app_id, now) do
          "<:#{name}:#{id}>"
        else
          _ -> nil
        end

      id ->
        "<:#{name}:#{id}>"
    end
  end

  defp emoji_id(name, champion_id, app_id) do
    now = System.system_time(:second)
    cache = cache(app_id, now)

    case Map.get(cache.emojis, name) do
      nil -> maybe_create(cache, name, champion_id, app_id, now)
      id -> {:ok, id}
    end
  end

  defp cache(app_id, now) do
    case :persistent_term.get(@cache_key, :missing) do
      %{app_id: ^app_id} = cache -> maybe_load(cache, app_id, now)
      _ -> maybe_load(empty_cache(app_id), app_id, now)
    end
  end

  defp maybe_load(%{loaded: true} = cache, _app_id, _now), do: cache

  defp maybe_load(cache, app_id, now) do
    if now >= cache.retry_at do
      case BoundedCall.run(fn -> Api.request(:get, route(app_id)) end, label: "list_emojis") do
        {:ok, body} -> store_listing(cache, app_id, body, now)
        _ -> store_failure(cache, now)
      end
    else
      cache
    end
  rescue
    _ -> store_failure(cache, now)
  catch
    _, _ -> store_failure(cache, now)
  end

  defp store_listing(cache, app_id, body, now) do
    with {:ok, %{"items" => items}} when is_list(items) <- decode(body) do
      emojis =
        Map.new(items, fn item ->
          {Map.get(item, "name"), Map.get(item, "id")}
        end)
        |> Map.reject(fn {name, id} -> not is_binary(name) or is_nil(id) end)

      updated = %{cache | app_id: app_id, emojis: emojis, loaded: true, retry_at: 0}
      :persistent_term.put(@cache_key, updated)
      updated
    else
      _ -> store_failure(cache, now)
    end
  end

  defp maybe_create(cache, name, champion_id, app_id, now) do
    retry_at = Map.get(cache.champion_retry_at, champion_id, 0)

    if now >= retry_at do
      create(cache, name, champion_id, app_id, now)
    else
      :error
    end
  end

  defp create(cache, name, champion_id, app_id, now) do
    with icon_url when is_binary(icon_url) <- Champions.icon_url(champion_id),
         {:ok, %{status: 200, body: image}} <- Req.get(url: icon_url, retry: false),
         {:ok, body} <-
           BoundedCall.run(
             fn ->
               Api.request(:post, route(app_id), %{
                 "name" => name,
                 "image" => "data:image/png;base64,#{Base.encode64(image)}"
               })
             end,
             label: "create_emoji"
           ),
         {:ok, emoji} <- decode(body),
         id when not is_nil(id) <- Map.get(emoji, "id") do
      updated = put_in(cache, [:emojis, name], id)
      :persistent_term.put(@cache_key, updated)
      {:ok, id}
    else
      _ -> store_champion_failure(cache, champion_id, now)
    end
  rescue
    _ -> store_champion_failure(cache, champion_id, now)
  catch
    _, _ -> store_champion_failure(cache, champion_id, now)
  end

  defp maybe_create_league_logo(cache, name, app_id, now) do
    retry_at = Map.get(cache.champion_retry_at, :league_logo, 0)

    if now >= retry_at do
      create_league_logo(cache, name, app_id, now)
    else
      :error
    end
  end

  defp create_league_logo(cache, name, app_id, now) do
    image_path = Application.app_dir(:ddbm_discord, "priv/emoji/league_logo.png")

    with {:ok, image} <- File.read(image_path),
         {:ok, body} <-
           BoundedCall.run(
             fn ->
               Api.request(:post, route(app_id), %{
                 "name" => name,
                 "image" => "data:image/png;base64,#{Base.encode64(image)}"
               })
             end,
             label: "create_league_logo"
           ),
         {:ok, emoji} <- decode(body),
         id when not is_nil(id) <- Map.get(emoji, "id") do
      updated = put_in(cache, [:emojis, name], id)
      :persistent_term.put(@cache_key, updated)
      {:ok, id}
    else
      _ -> store_champion_failure(cache, :league_logo, now)
    end
  rescue
    _ -> store_champion_failure(cache, :league_logo, now)
  catch
    _, _ -> store_champion_failure(cache, :league_logo, now)
  end

  defp store_failure(cache, now) do
    updated = %{cache | retry_at: now + @retry_seconds}
    :persistent_term.put(@cache_key, updated)
    updated
  end

  defp store_champion_failure(cache, champion_id, now) do
    updated = put_in(cache, [:champion_retry_at, champion_id], now + @retry_seconds)
    :persistent_term.put(@cache_key, updated)
    :error
  end

  defp empty_cache(app_id) do
    %{app_id: app_id, emojis: %{}, loaded: false, retry_at: 0, champion_retry_at: %{}}
  end

  defp decode(body) when is_binary(body), do: Jason.decode(body)
  defp decode(body) when is_map(body), do: {:ok, body}
  defp decode(_body), do: :error

  defp sanitize(slug), do: String.replace(slug, ~r/[^a-zA-Z0-9_]/, "")
  defp route(app_id), do: "/applications/#{app_id}/emojis"
end
