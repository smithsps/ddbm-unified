defmodule Ddbm.Workers.GatewayHealthCheckWorker do
  @moduledoc false

  use Oban.Worker, queue: :discord, max_attempts: 1

  defdelegate perform(job), to: Ddbm.Workers.HealthCheckWorker
end
