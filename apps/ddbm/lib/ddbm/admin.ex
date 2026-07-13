defmodule Ddbm.Admin do
  @moduledoc """
  Shared admin authorization based on a configured allowlist of Discord ids.

  The list comes from `config :ddbm_web, :admin_discord_ids` (a comma-separated
  string, set from `ADMIN_DISCORD_IDS` in `config/runtime.exs`).
  """

  @doc "Returns true if the given Discord id is a configured admin."
  @spec admin?(String.t() | integer() | nil) :: boolean()
  def admin?(nil), do: false

  def admin?(discord_id) do
    to_string(discord_id) in admin_ids()
  end

  @doc "Returns the configured admin Discord ids as a list of strings."
  @spec admin_ids() :: [String.t()]
  def admin_ids do
    :ddbm_web
    |> Application.get_env(:admin_discord_ids, "")
    |> String.split(",")
    |> Enum.map(&String.trim/1)
    |> Enum.reject(&(&1 == ""))
  end
end
