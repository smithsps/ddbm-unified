defmodule Ddbm.Workers.DiscordMemberSyncWorkerTest do
  use ExUnit.Case, async: false

  alias Ddbm.Workers.DiscordMemberSyncWorker

  test "perform/1 does not raise when the cron-scheduled job has no guild_id arg" do
    previous = Application.get_env(:ddbm_discord, :guild_id)
    Application.delete_env(:ddbm_discord, :guild_id)
    on_exit(fn -> previous && Application.put_env(:ddbm_discord, :guild_id, previous) end)

    # This is exactly the shape config/config.exs's weekly cron entry produces
    # (`{"0 3 */7 * *", Ddbm.Workers.DiscordMemberSyncWorker}` passes no args),
    # which previously crashed every run with a FunctionClauseError.
    assert :ok = DiscordMemberSyncWorker.perform(%Oban.Job{args: %{}})
  end
end
