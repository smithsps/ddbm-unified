defmodule Ddbm.Lolstats.Client do
  @moduledoc """
  Thin Req client for the lolstats-friends API (live game feed and match
  results), used by the Riot auto-betting worker.

  Configured via:

      config :ddbm, Ddbm.Lolstats.Client,
        base_url: "http://lolstats.example:8001",
        req_options: [...]

  `base_url` comes from `LOLSTATS_API_URL` in `config/runtime.exs`; when it is
  unset the whole feature is off (`configured?/0` returns false and the worker
  no-ops). `req_options` exists so the test env can plug in `Req.Test` stubs.
  """

  @doc "Returns true when a lolstats base URL is configured."
  @spec configured?() :: boolean()
  def configured? do
    is_binary(config()[:base_url])
  end

  @doc """
  Fetches the live game feed. Returns `{:ok, %{"updated_at" => iso8601 | nil,
  "games" => [game]}}` or `{:error, reason}`.
  """
  @spec live_games() :: {:ok, map()} | {:error, term()}
  def live_games do
    case request("/api/live") do
      {:ok, %Req.Response{status: 200, body: body}} when is_map(body) -> {:ok, body}
      {:ok, %Req.Response{status: status}} -> {:error, {:http_status, status}}
      {:error, error} -> {:error, error}
    end
  end

  @doc """
  Fetches the final result for a Riot match id (e.g. `"NA1_123"`). Returns
  `{:ok, result}`, `{:error, :not_found}` while lolstats has not ingested the
  match yet, or `{:error, reason}`.
  """
  @spec match_result(String.t()) :: {:ok, map()} | {:error, :not_found | term()}
  def match_result(riot_match_id) do
    case request("/api/matches/#{riot_match_id}/result") do
      {:ok, %Req.Response{status: 200, body: body}} when is_map(body) -> {:ok, body}
      {:ok, %Req.Response{status: 404}} -> {:error, :not_found}
      {:ok, %Req.Response{status: status}} -> {:error, {:http_status, status}}
      {:error, error} -> {:error, error}
    end
  end

  @doc """
  Fetches the Riot account puuids for a friend's display name. Returns
  `{:ok, [puuid]}`, `{:error, :not_found}`, or `{:error, reason}`.
  """
  @spec player_accounts(String.t()) :: {:ok, [String.t()]} | {:error, :not_found | term()}
  def player_accounts(display_name) do
    case request("/api/players/#{URI.encode(display_name)}/accounts") do
      {:ok, %Req.Response{status: 200, body: body}} -> {:ok, extract_puuids(body)}
      {:ok, %Req.Response{status: 404}} -> {:error, :not_found}
      {:ok, %Req.Response{status: status}} -> {:error, {:http_status, status}}
      {:error, error} -> {:error, error}
    end
  end

  ## Internal

  defp request(path) do
    [base_url: config()[:base_url], url: path, retry: false]
    |> Keyword.merge(config()[:req_options] || [])
    |> Req.request()
  end

  defp extract_puuids(body) when is_list(body) do
    Enum.flat_map(body, fn
      %{"puuid" => puuid} when is_binary(puuid) -> [puuid]
      puuid when is_binary(puuid) -> [puuid]
      _ -> []
    end)
  end

  defp extract_puuids(%{"accounts" => accounts}), do: extract_puuids(accounts)
  defp extract_puuids(_), do: []

  defp config, do: Application.get_env(:ddbm, __MODULE__, [])
end
