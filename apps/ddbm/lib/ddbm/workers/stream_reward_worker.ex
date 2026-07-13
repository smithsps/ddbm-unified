defmodule Ddbm.Workers.StreamRewardWorker do
  @moduledoc """
  Awards the coin reward for a completed stream session.

  Enqueued when a session closes (from `Ddbm.Discord.end_stream/2` and the
  `:READY` stale-session cleanup). Idempotent: `Ddbm.Economy.award_stream_reward/1`
  is keyed to the session id, so re-running the job never double-pays.
  """

  use Oban.Worker, queue: :default, max_attempts: 3

  require Logger
  alias Ddbm.{Discord, Economy}

  @impl Oban.Worker
  def perform(%Oban.Job{args: %{"stream_session_id" => session_id}}) do
    case Discord.get_stream_session(session_id) do
      nil ->
        Logger.warning("StreamRewardWorker: session #{inspect(session_id)} not found")
        :ok

      session ->
        case Economy.award_stream_reward(session) do
          {:ok, %Ddbm.Economy.LedgerEntry{amount: amount}} ->
            Logger.info(
              "Awarded #{amount} coins to #{session.discord_id} for stream session #{session.id}"
            )

          {:ok, reason} ->
            Logger.debug("No stream reward for session #{session.id} (#{inspect(reason)})")
        end

        :ok
    end
  end
end
