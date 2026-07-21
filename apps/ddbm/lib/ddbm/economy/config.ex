defmodule Ddbm.Economy.Config do
  @moduledoc """
  Tunable knobs for the coin economy and betting.

  Each knob has a compile-time default that can be overridden at runtime via:

      config :ddbm, Ddbm.Economy,
        starting_grant: 1000,
        daily_claim: 100
  """

  @defaults [
    starting_grant: 500,
    daily_claim: 50,
    stream_reward_per_15_min: 10,
    stream_reward_daily_cap: 120,
    stream_minimum_seconds: 600,
    house_match_per_person: 100,
    max_payout_multiple: 5,
    streak_threshold: 3,
    streak_base_multiplier_bps: 2000,
    streak_multiplier_step_bps: 500,
    streak_max_multiplier_bps: 3000,
    default_locks_in_minutes: 10,
    max_open_matches_per_creator: 2,
    auto_match_locks_in_minutes: 5,
    auto_result_timeout_minutes: 45,
    tracked_search_timeout_minutes: 180,
    tracked_game_grace_minutes: 180,
    tracked_lock_deadline_minutes: 5
  ]

  @doc "Returns all knobs as a keyword list (defaults merged with overrides)."
  @spec all() :: keyword()
  def all do
    overrides = Application.get_env(:ddbm, Ddbm.Economy, [])
    Keyword.merge(@defaults, overrides)
  end

  for {key, default} <- @defaults do
    @doc "Returns the configured `#{key}` (default: #{inspect(default)})."
    @spec unquote(key)() :: integer()
    def unquote(key)() do
      :ddbm
      |> Application.get_env(Ddbm.Economy, [])
      |> Keyword.get(unquote(key), unquote(default))
    end
  end
end
