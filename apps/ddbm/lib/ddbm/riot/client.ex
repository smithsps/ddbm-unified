defmodule Ddbm.Riot.Client do
  @moduledoc "Direct Riot Account-v1, Spectator-v5, and Match-v5 client."

  alias Ddbm.Riot.{MatchCache, RateLimiter}

  @match_ttl :timer.hours(6)
  @negative_ttl :timer.seconds(30)

  def configured?, do: is_binary(config()[:api_key]) and config()[:api_key] != ""

  def account_by_riot_id(game_name, tag_line, route) do
    path = "/riot/account/v1/accounts/by-riot-id/#{segment(game_name)}/#{segment(tag_line)}"
    request(:history, regional_url(route), path, &normalize_account/1)
  end

  def account_by_puuid(puuid, route) do
    request(
      :history,
      regional_url(route),
      "/riot/account/v1/accounts/by-puuid/#{segment(puuid)}",
      &normalize_account/1
    )
  end

  def active_game(puuid, platform)
      when is_binary(puuid) and puuid != "" and is_binary(platform) and platform != "" do
    request(
      :discovery,
      platform_url(platform),
      "/lol/spectator/v5/active-games/by-summoner/#{segment(puuid)}",
      &normalize_game/1
    )
  end

  def active_game(_puuid, _platform), do: {:error, :invalid_platform}

  def active_game_tracking(puuid, platform)
      when is_binary(puuid) and puuid != "" and is_binary(platform) and platform != "" do
    request(
      :tracking,
      platform_url(platform),
      "/lol/spectator/v5/active-games/by-summoner/#{segment(puuid)}",
      &normalize_game/1
    )
  end

  def active_game_tracking(_puuid, _platform), do: {:error, :invalid_platform}

  def match_ids(puuid, route, since, count \\ 5) do
    params = [startTime: unix(since), count: count]

    request(
      :history,
      regional_url(route),
      "/lol/match/v5/matches/by-puuid/#{segment(puuid)}/ids",
      &normalize_ids/1,
      params
    )
  end

  def match(match_id, route) when is_binary(route) and route != "" do
    key = {String.upcase(route), match_id}

    case cache_get(key) do
      {:ok, value} -> value
      :miss -> fetch_match(key, match_id, route)
    end
  end

  def match(_match_id, _route), do: {:error, :invalid_route}

  defp fetch_match(key, match_id, route) do
    result =
      request(
        :settlement,
        regional_url(route),
        "/lol/match/v5/matches/#{segment(match_id)}",
        &normalize_match/1
      )

    case result do
      {:ok, _} -> cache_put(key, result, @match_ttl)
      {:error, :not_found} -> cache_put(key, result, @negative_ttl)
      _ -> :ok
    end

    result
  end

  defp request(class, base_url, path, normalizer, params \\ []) do
    cond do
      not configured?() ->
        {:error, :not_configured}

      true ->
        case RateLimiter.acquire(class) do
          :ok -> do_request(base_url, path, normalizer, params)
          {:defer, milliseconds} -> {:error, {:rate_limited, milliseconds}}
        end
    end
  end

  defp do_request(base_url, path, normalizer, params) do
    options = [
      base_url: base_url,
      url: path,
      params: params,
      headers: [{"x-riot-token", config()[:api_key]}],
      retry: false
    ]

    case Req.request(Keyword.merge(options, config()[:req_options] || [])) do
      {:ok, %Req.Response{} = response} ->
        RateLimiter.observe(response.headers, response.status)
        response_result(response, normalizer)

      {:error, _} ->
        {:error, :transport}
    end
  end

  defp response_result(%{status: 200, body: body}, normalizer) do
    case normalizer.(body) do
      nil -> {:error, :invalid_response}
      value -> {:ok, value}
    end
  end

  defp response_result(%{status: 404}, _), do: {:error, :not_found}

  defp response_result(%{status: 429, headers: headers}, _) do
    seconds = headers |> header("retry-after") |> integer(1)
    {:error, {:rate_limited, seconds * 1_000}}
  end

  defp response_result(%{status: status}, _) when status >= 500, do: {:error, :retryable}
  defp response_result(%{status: status}, _), do: {:error, {:http_status, status}}

  defp normalize_account(%{"puuid" => puuid} = body) when is_binary(puuid) do
    %{puuid: puuid, game_name: body["gameName"], tag_line: body["tagLine"]}
  end

  defp normalize_account(_), do: nil

  defp normalize_ids(ids) when is_list(ids), do: Enum.filter(ids, &is_binary/1)
  defp normalize_ids(_), do: nil

  defp normalize_game(%{"gameId" => game_id, "platformId" => platform} = body) do
    %{
      game_id: to_string(game_id),
      platform_id: String.upcase(platform),
      match_id: "#{String.upcase(platform)}_#{game_id}",
      queue_id: body["gameQueueConfigId"],
      started_at: millis_datetime(body["gameStartTime"]),
      participants: Enum.map(body["participants"] || [], &normalize_live_participant/1)
    }
  end

  defp normalize_game(_), do: nil

  defp normalize_live_participant(body) do
    %{puuid: body["puuid"], team_id: body["teamId"], champion_id: body["championId"]}
  end

  defp normalize_match(%{"metadata" => metadata, "info" => info}) do
    started_at = millis_datetime(info["gameStartTimestamp"] || info["gameCreation"])
    ended_at = millis_datetime(info["gameEndTimestamp"])
    duration = info["gameDuration"]

    %{
      match_id: metadata["matchId"],
      game_id: info["gameId"] && to_string(info["gameId"]),
      platform_id: info["platformId"],
      queue_id: info["queueId"],
      started_at: started_at,
      ended_at:
        ended_at ||
          (started_at && is_integer(duration) && DateTime.add(started_at, duration, :second)),
      duration_seconds: duration,
      participants: Enum.map(info["participants"] || [], &normalize_match_participant/1)
    }
  end

  defp normalize_match(_), do: nil

  defp normalize_match_participant(body),
    do: %{puuid: body["puuid"], win: body["win"], team_id: body["teamId"]}

  defp regional_url(route) when is_binary(route) and route != "",
    do: config()[:regional_base_url] || "https://#{String.downcase(route)}.api.riotgames.com"

  defp platform_url(platform) when is_binary(platform) and platform != "",
    do: config()[:platform_base_url] || "https://#{String.downcase(platform)}.api.riotgames.com"

  defp segment(value), do: URI.encode(to_string(value), &URI.char_unreserved?/1)
  defp unix(%DateTime{} = value), do: DateTime.to_unix(value)
  defp unix(value) when is_integer(value), do: value

  defp millis_datetime(value) when is_integer(value) and value > 0 do
    case DateTime.from_unix(value, :millisecond) do
      {:ok, datetime} -> DateTime.truncate(datetime, :second)
      _ -> nil
    end
  end

  defp millis_datetime(_), do: nil

  defp header(headers, wanted) do
    Enum.find_value(headers, fn {key, value} ->
      if String.downcase(to_string(key)) == wanted, do: value
    end)
  end

  defp integer(value, default) when is_binary(value),
    do:
      case(Integer.parse(value),
        do: (
          {n, _} -> n
          _ -> default
        )
      )

  defp integer([value | _], default), do: integer(value, default)

  defp integer(_, default), do: default

  defp cache_get(key) do
    MatchCache.get(key)
  catch
    :exit, _ -> :miss
  end

  defp cache_put(key, value, ttl) do
    MatchCache.put(key, value, ttl)
  catch
    :exit, _ -> :ok
  end

  defp config, do: Application.get_env(:ddbm, __MODULE__, [])
end
