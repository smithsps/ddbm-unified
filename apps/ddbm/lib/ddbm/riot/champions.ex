defmodule Ddbm.Riot.Champions do
  @moduledoc "Resolves Riot champion ids using Data Dragon with a stale cache."

  @cache_key {__MODULE__, :cache}
  @day_seconds 24 * 60 * 60
  @retry_seconds 5 * 60

  def display_name(nil), do: nil

  def display_name(champion_id) do
    champion_id = normalize_id(champion_id)
    cache = cache()

    case Map.get(cache.mapping, champion_id) do
      %{name: name} -> name
      _ -> "Champion #{champion_id}"
    end
  rescue
    _ -> "Champion #{champion_id}"
  end

  @doc "Returns the Data Dragon slug for a champion id, or nil when unknown."
  def slug(nil), do: nil

  def slug(champion_id) do
    champion_id = normalize_id(champion_id)
    cache = cache()

    case Map.get(cache.mapping, champion_id) do
      %{slug: slug} -> slug
      _ -> nil
    end
  rescue
    _ -> nil
  end

  @doc "Returns the Data Dragon icon URL for a champion id, or nil when unknown."
  def icon_url(nil), do: nil

  def icon_url(champion_id) do
    champion_id = normalize_id(champion_id)
    cache = cache()

    with %{name: _name, slug: slug} <- Map.get(cache.mapping, champion_id),
         version when is_binary(version) <- cache.version do
      "https://ddragon.leagueoflegends.com/cdn/#{version}/img/champion/#{slug}.png"
    else
      _ -> nil
    end
  rescue
    _ -> nil
  end

  @doc "Builds an integer-id to champion metadata mapping from Data Dragon bodies."
  def build_mapping([_version | _], %{"data" => champions}) when is_map(champions) do
    Map.new(champions, fn {slug, %{"key" => key, "name" => name}} ->
      {String.to_integer(key), %{name: name, slug: slug}}
    end)
  rescue
    _ -> %{}
  end

  def build_mapping(_, _), do: %{}

  defp cache do
    config = Application.get_env(:ddbm, __MODULE__, [])

    case {:persistent_term.get(@cache_key, :missing), Keyword.get(config, :enabled, true)} do
      {:missing, true} ->
        now = System.system_time(:second)
        stale = %{mapping: %{}, version: nil, fetched_at: 0, retry_at: now + @retry_seconds}
        :persistent_term.put(@cache_key, stale)
        refresh(config, stale)
        :persistent_term.get(@cache_key)

      {:missing, _} ->
        %{mapping: %{}, version: nil, fetched_at: 0, retry_at: 0}

      {cache, _} ->
        maybe_refresh(cache, config)
        cache
    end
  end

  defp maybe_refresh(cache, config) do
    now = System.system_time(:second)

    if Keyword.get(config, :enabled, true) and now >= cache.retry_at and
         now - cache.fetched_at >= @day_seconds do
      claimed = Map.put(cache, :retry_at, now + @retry_seconds)

      if :persistent_term.get(@cache_key, cache) == cache do
        :persistent_term.put(@cache_key, claimed)
        Task.start(fn -> refresh(config, claimed) end)
      end
    end
  end

  defp refresh(config, stale) do
    base = Keyword.get(config, :base_url, "https://ddragon.leagueoflegends.com")
    req_options = Keyword.get(config, :req_options, [])

    with {:ok, %{status: 200, body: versions}} <-
           Req.get([url: "#{base}/api/versions.json"] ++ req_options),
         [version | _] <- versions,
         {:ok, %{status: 200, body: body}} <-
           Req.get([url: "#{base}/cdn/#{version}/data/en_US/champion.json"] ++ req_options),
         mapping when map_size(mapping) > 0 <- build_mapping(versions, body) do
      :persistent_term.put(@cache_key, %{
        mapping: mapping,
        version: version,
        fetched_at: System.system_time(:second),
        retry_at: 0
      })
    else
      _ -> :persistent_term.put(@cache_key, stale)
    end
  rescue
    _ -> :persistent_term.put(@cache_key, stale)
  end

  defp normalize_id(id) when is_integer(id), do: id
  defp normalize_id(id) when is_binary(id), do: String.to_integer(id)
  defp normalize_id(id), do: id
end
