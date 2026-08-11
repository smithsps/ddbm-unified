defmodule DdbmDiscord.BoundedCall do
  @moduledoc """
  Runs a function with a hard time limit, converting a hang or a crash into an
  ordinary `{:error, reason}` return instead of blocking or crashing the caller.

  Exists because a Nostrum REST call has, in production, wedged after a transient
  network error and never returned — no crash, no error, no log line. Callers like
  MatchBoard and RoleMenuBoard process their mailbox one message at a time, so a
  single hung call silently stopped every future message from posting, with
  nothing to indicate why.

  Note: killing the task on timeout stops the caller from waiting, not the
  underlying HTTP request. A Discord create/edit that succeeds server-side after
  timing out can be retried as a duplicate; this is an accepted tradeoff versus
  indefinite silence.
  """

  require Logger

  @default_timeout_ms 15_000

  @spec run((-> term()), keyword()) :: term() | {:error, :timeout} | {:error, term()}
  def run(fun, opts \\ []) do
    label = Keyword.get(opts, :label, "call")
    timeout_ms = Keyword.get(opts, :timeout_ms, @default_timeout_ms)
    supervisor = Keyword.get(opts, :supervisor, DdbmDiscord.TaskSupervisor)

    task = Task.Supervisor.async_nolink(supervisor, fun)

    case Task.yield(task, timeout_ms) || Task.shutdown(task, :brutal_kill) do
      {:ok, result} ->
        result

      {:exit, reason} ->
        Logger.warning("BoundedCall: #{label} crashed: #{inspect(reason)}")
        {:error, reason}

      nil ->
        Logger.warning("BoundedCall: #{label} timed out after #{timeout_ms}ms")
        {:error, :timeout}
    end
  end
end
