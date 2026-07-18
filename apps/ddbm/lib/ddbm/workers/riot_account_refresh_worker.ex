defmodule Ddbm.Workers.RiotAccountRefreshWorker do
  @moduledoc "Refreshes cached Riot IDs for every linked account once a day."

  use Oban.Worker, queue: :betting, max_attempts: 1

  alias Ddbm.Riot

  @impl Oban.Worker
  def perform(%Oban.Job{}) do
    if Riot.integration_available?() do
      case Riot.refresh_all_accounts() do
        :ok -> :ok
        {:rate_limited, _milliseconds} -> :ok
      end
    else
      :ok
    end
  end
end
