defmodule Ddbm.Workers.MatchLockWorker do
  @moduledoc """
  Periodic sweep (Oban cron, queue `:betting`) that flips `open` matches whose
  `locks_at` has passed to `locked`, broadcasting each change so live embeds and
  the web UI reflect the locked state.

  Betting is already safe without this via the `locks_at` check in `place_bet`;
  this only performs the visual state transition.
  """

  use Oban.Worker,
    queue: :betting,
    max_attempts: 3,
    unique: [period: 90, states: [:available, :scheduled, :executing]]

  require Logger
  alias Ddbm.Betting

  @impl Oban.Worker
  def timeout(_job), do: :timer.minutes(2)

  @impl Oban.Worker
  def perform(%Oban.Job{}) do
    case Betting.auto_lock_due_matches() do
      [] -> :ok
      locked -> Logger.info("Auto-locked #{length(locked)} match(es)")
    end

    :ok
  end
end
