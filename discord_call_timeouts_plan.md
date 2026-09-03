# Plan: bound every outbound Discord REST call with a timeout

## Background

On 2026-08-10 a market-message edit crashed on a bad `allowed_mentions` map
(fixed in `5d5e923`). Separately — and this is what this plan fixes — right
after that fix deployed, an edit to that same message hit a transient
network error (`upstream connect error... immediate connect error: No such
file or directory`, logged at 23:38 EDT). After that one log line, **nothing
posted to the betting channel for the next ~19 hours**, with zero crash logs
and zero further error logs. Riot polling (a separate Oban-driven path) kept
discovering and resolving matches the whole time — only the Discord-posting
side went dark.

Root cause: `DdbmDiscord.MatchBoard` is a single `GenServer` that processes
its mailbox one message at a time (`apps/ddbm_discord/lib/ddbm_discord/match_board.ex:1-17`).
Nothing bounds how long a Nostrum REST call is allowed to take. If a call
hangs instead of erroring — for any reason, this was just one instance —
the GenServer sits blocked on it forever. No crash (nothing raised), no log
(nothing timed out), just silence. Every subsequent match's embed queues up
behind the stuck call and never gets processed. Restarting the container
was the only thing that cleared it.

`DdbmDiscord.RoleMenuBoard` (`apps/ddbm_discord/lib/ddbm_discord/role_menu_board.ex`)
is an near-identical single-GenServer/no-timeout structure and is equally
exposed. `DdbmDiscord.RecordRoleReconciler`'s `reconcile/1` has a `rescue`
(`apps/ddbm_discord/lib/ddbm_discord/record_role_reconciler.ex:67-70`), but
`rescue` only catches *raised* exceptions — it does nothing for a call that
simply never returns, so it has the same latent gap.

The codebase already has one instance of exactly the right fix for this
class of bug: `Ddbm.Workers.GatewayHealthCheckWorker` bounds a
possibly-wedged Nostrum call with `Task.async` + `Task.yield`/`Task.shutdown`
(`apps/ddbm/lib/ddbm/workers/gateway_health_check_worker.ex:43-50`), because
Nostrum's own gateway watchdog "only fires once a shard reaches `:connected`
state; if the underlying `gen_statem` wedges earlier... nothing in its
supervision tree ever notices." Same failure shape, different subsystem —
apply the same idea to the REST/HTTP call path.

## Why the seam fix covers *every* Discord connection, not just betting

Every outbound Discord REST call in `ddbm_discord`, with no exceptions,
already goes through one seam: `DdbmDiscord.DiscordApi`
(`apps/ddbm_discord/lib/ddbm_discord/discord_api.ex`), which delegates to
`DdbmDiscord.DiscordApi.NostrumApi`
(`apps/ddbm_discord/lib/ddbm_discord/discord_api/nostrum_api.ex`) in
production. Confirmed by grep — every caller:

- `DdbmDiscord.MatchBoard` — market message create/edit/delete, results post
- `DdbmDiscord.RoleMenuBoard` — role menu message create/edit
- `DdbmDiscord.RecordRoleReconciler` — guild roles, add/remove member role, announce message
- `DdbmDiscord.CommandSyncer` — bulk slash-command overwrite
- `DdbmDiscord.NotificationRole` — guild roles, add/remove member role
- `DdbmDiscord.MemberSync`, `DdbmDiscord.GuildRoleProvider` — guild member/roles lookups
- `DdbmDiscord.RoleMenuInteractions` — add/remove member role, delete interaction response
- `DdbmDiscord.MessageUpsert` — shared create/edit helper used by both boards
- `DdbmDiscord.Helpers.Interaction` — interaction responses used by slash-command handlers

Bounding the call at this one seam fixes it everywhere at once, with **no
caller-side changes required**: every caller already pattern-matches
`{:error, reason}` from these functions (that's the existing contract), so a
call that used to hang and now returns `{:error, :timeout}` is handled by
code that's already there.

## Design

### 1. `DdbmDiscord.BoundedCall` (new module)

A small, directly-testable wrapper — no Nostrum/Discord involved, so it can
be unit tested with plain functions (sleep / raise / return):

```elixir
# apps/ddbm_discord/lib/ddbm_discord/bounded_call.ex
defmodule DdbmDiscord.BoundedCall do
  @moduledoc """
  Runs a function with a hard time limit, converting a hang *or* a crash
  into an ordinary `{:error, reason}` return instead of blocking or
  crashing the caller.

  Exists because a Nostrum REST call has, in production, wedged after a
  transient network error and never returned — no crash, no error, no log
  line. Callers like `MatchBoard` and `RoleMenuBoard` process their mailbox
  one message at a time, so a single hung call silently stopped every
  future message from posting, with nothing to indicate why.

  Note: killing the task on timeout stops the caller from waiting, not the
  underlying HTTP request. If a Discord create/edit call times out but the
  request had already succeeded server-side, the caller won't have the
  resulting message id and a later retry can post a duplicate message. This
  is an accepted tradeoff versus indefinite silence, not a bug.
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
```

Uses `Task.Supervisor.async_nolink/2`, **not** bare `Task.async/1`. This
matters: `Task.async/1` links the caller to the task, so if the wrapped
function *raises*, the crash propagates to the caller immediately (before
`Task.yield` ever runs) unless the caller traps exits — `GatewayHealthCheckWorker`
gets away with plain `Task.async` because it's a one-shot Oban job attempt
where that's an acceptable outcome. Here the caller is a long-lived
singleton GenServer we specifically don't want crashed by a Discord-side
failure, so `async_nolink` + explicit `{:exit, reason}` handling is the
correct choice.

### 2. Task.Supervisor in the bot's supervision tree

`apps/ddbm_discord/lib/ddbm_discord/application.ex:8-19` currently:

```elixir
      if Application.get_env(:ddbm_discord, :start_bot, true) do
        IO.puts("\n==> Starting Discord bot...")

        [
          DdbmDiscord.RolePanelTracker,
          DdbmDiscord.Consumer,
          DdbmDiscord.CommandSyncer,
          DdbmDiscord.MatchBoard,
          DdbmDiscord.RecordRoleReconciler,
          DdbmDiscord.RoleMenuBoard
        ]
```

Add the supervisor as the first child so it's available before anything that
might call Discord:

```elixir
        [
          {Task.Supervisor, name: DdbmDiscord.TaskSupervisor},
          DdbmDiscord.RolePanelTracker,
          DdbmDiscord.Consumer,
          DdbmDiscord.CommandSyncer,
          DdbmDiscord.MatchBoard,
          DdbmDiscord.RecordRoleReconciler,
          DdbmDiscord.RoleMenuBoard
        ]
```

This lives inside the same `start_bot` conditional as everything else,
which is correct: `NostrumApi` (the only thing that reads
`DdbmDiscord.TaskSupervisor`) is only ever exercised in production/dev when
the bot itself is running.

### 3. Wrap every function in `NostrumApi`

`apps/ddbm_discord/lib/ddbm_discord/discord_api/nostrum_api.ex` — replace
the whole file:

```elixir
defmodule DdbmDiscord.DiscordApi.NostrumApi do
  @moduledoc """
  Production `DdbmDiscord.DiscordApi` implementation delegating to Nostrum.

  Every call is bounded by `BoundedCall` — see its moduledoc for why.
  """

  @behaviour DdbmDiscord.DiscordApi

  alias DdbmDiscord.BoundedCall
  alias Nostrum.Api

  @impl true
  def create_interaction_response(interaction, response),
    do: bounded("create_interaction_response", fn -> Api.Interaction.create_response(interaction, response) end)

  @impl true
  def delete_interaction_response(interaction),
    do: bounded("delete_interaction_response", fn -> Api.Interaction.delete_response(interaction) end)

  @impl true
  def create_message(channel_id, options),
    do: bounded("create_message", fn -> Api.Message.create(channel_id, options) end)

  @impl true
  def edit_message(channel_id, message_id, options),
    do: bounded("edit_message", fn -> Api.Message.edit(channel_id, message_id, options) end)

  @impl true
  def delete_message(channel_id, message_id),
    do: bounded("delete_message", fn -> Api.Message.delete(channel_id, message_id) end)

  @impl true
  def bulk_overwrite_guild_commands(app_id, guild_id, commands),
    do:
      bounded("bulk_overwrite_guild_commands", fn ->
        Api.ApplicationCommand.bulk_overwrite_guild_commands(app_id, guild_id, commands)
      end)

  @impl true
  def guild_member(guild_id, user_id),
    do: bounded("guild_member", fn -> Api.Guild.member(guild_id, user_id) end)

  @impl true
  def guild_roles(guild_id),
    do: bounded("guild_roles", fn -> Api.Guild.roles(guild_id) end)

  @impl true
  def add_member_role(guild_id, user_id, role_id),
    do: bounded("add_member_role", fn -> Api.Guild.add_member_role(guild_id, user_id, role_id) end)

  @impl true
  def remove_member_role(guild_id, user_id, role_id),
    do: bounded("remove_member_role", fn -> Api.Guild.remove_member_role(guild_id, user_id, role_id) end)

  @timeout_ms 15_000

  defp bounded(label, fun),
    do: BoundedCall.run(fun, label: label, timeout_ms: @timeout_ms)
end
```

15s default: generous versus normal Discord REST latency (typically
sub-second), short enough that a wedged board recovers in seconds instead of
indefinitely. Hardcoded as `@timeout_ms 15_000` rather than an
`Application.get_env` override — there's no runtime-tunable config path in
this app (prod config changes go through the Nix+sops rebuild/redeploy flow
per `CLAUDE.md`'s Deploy section, same cost as changing the constant), and
nothing else reads it, so a plain module attribute is simpler for the same
result.

**Accepted tradeoff — read before implementing:** if a call times out and
`BoundedCall` kills the task, the underlying Nostrum ratelimiter request can
still be in flight against Discord's real API — `Task.shutdown(:brutal_kill)`
stops the *caller* from waiting, it doesn't cancel the HTTP request. If that
request actually succeeds after the timeout fires, the caller has already
recorded `{:error, :timeout}` and moved on without storing the resulting
`discord_message_id`; the next `{:match_changed, ...}` event or reconcile
pass will see no stored id and post a second message for the same match.
This is a real but narrow window (only matters if the *response* — not the
request — is what's slow) and is strictly better than yesterday's failure
mode (indefinite silence, zero messages), so it's an accepted tradeoff, not
something this plan needs to solve. Worth a one-line comment in
`BoundedCall`'s moduledoc so a future reader doesn't have to rediscover it.

Note this file is the *only* place the timeout applies. `DdbmDiscord.DiscordApi`
itself (the behaviour/delegator) and `DdbmDiscord.DiscordApiMock` (the Mox
mock used by every existing test) stay untouched — so no existing test
changes behavior, no `Mox.allow/3` gymnastics needed for the async task,
and there's nothing to fix up across `match_board_test.exs`,
`command_syncer_test.exs`, `record_role_reconciler_test.exs`, etc.

### 4. Test: `apps/ddbm_discord/test/bounded_call_test.exs` (new)

```elixir
defmodule DdbmDiscord.BoundedCallTest do
  use ExUnit.Case, async: true

  alias DdbmDiscord.BoundedCall

  setup do
    sup = start_supervised!({Task.Supervisor, name: nil})
    {:ok, supervisor: sup}
  end

  test "returns the function's result on normal completion", %{supervisor: sup} do
    assert BoundedCall.run(fn -> {:ok, :done} end, supervisor: sup) == {:ok, :done}
  end

  test "returns {:error, :timeout} without crashing the caller when the call hangs", %{
    supervisor: sup
  } do
    assert BoundedCall.run(fn -> Process.sleep(:infinity) end,
             supervisor: sup,
             timeout_ms: 50
           ) == {:error, :timeout}
  end

  test "returns {:error, reason} without crashing the caller when the call raises", %{
    supervisor: sup
  } do
    assert {:error, {%RuntimeError{message: "boom"}, _stacktrace}} =
             BoundedCall.run(fn -> raise "boom" end, supervisor: sup)
  end
end
```

(Exact shape of the `{:error, reason}` crash case — `Task.yield`'s `{:exit,
reason}` for a raise is `{exception, stacktrace}`, confirm the pattern
against actual output while implementing rather than trusting this draft
verbatim.)

## Phase 2 (recommended, smaller, optional): defensive rescue in the two singleton board GenServers

The seam fix above converts *Discord I/O* failures — hangs and crashes
alike — into ordinary `{:error, reason}` tuples that every caller already
handles. It does **not** protect against a bug unrelated to Discord I/O
(e.g. `MarketMessage.message_options/2` raising on a malformed match struct)
crashing `MatchBoard.handle_info/2` outright, since that handler currently
has no `rescue` at all — only `MatchBoard.reconcile/1` does
(`apps/ddbm_discord/lib/ddbm_discord/match_board.ex:204-208`). A crash there
would surface as a normal, loud supervisor-restart crash log — a much better
failure mode than yesterday's silent one — but restart-looping the whole
board over one bad row is still worse than skipping that row and moving on,
which is exactly the pattern `reconcile/1` and
`RecordRoleReconciler.reconcile/1` already use.

`apps/ddbm_discord/lib/ddbm_discord/match_board.ex:47-59`, current:

```elixir
  @impl true
  def handle_info({:match_changed, match_id, guild_id}, state) do
    state =
      if handles_guild?(state, guild_id) do
        case Betting.get_match(match_id, guild_id) do
          nil -> state
          match -> render(match, state)
        end
      else
        state
      end

    {:noreply, state}
  end
```

Wrap the body:

```elixir
  @impl true
  def handle_info({:match_changed, match_id, guild_id}, state) do
    state =
      if handles_guild?(state, guild_id) do
        case Betting.get_match(match_id, guild_id) do
          nil -> state
          match -> render(match, state)
        end
      else
        state
      end

    {:noreply, state}
  rescue
    error ->
      Logger.error("MatchBoard: match #{match_id} render failed: #{Exception.message(error)}")
      {:noreply, state}
  end
```

Same shape for `apps/ddbm_discord/lib/ddbm_discord/role_menu_board.ex:40-47`:

```elixir
  @impl true
  def handle_info({:menu_changed, menu_id}, state) do
    case RoleMenus.get_menu(menu_id) do
      nil -> :ok
      menu -> upsert_message(menu)
    end

    {:noreply, state}
  rescue
    error ->
      Logger.error("RoleMenuBoard: menu #{menu_id} render failed: #{Exception.message(error)}")
      {:noreply, state}
  end
```

(`RoleMenuBoard` doesn't currently `require Logger` — add that too.)

### Tests for Phase 2

Add one case to `match_board_test.exs` and one to `role_menu_test.exs`
(role menu board coverage already lives there — `describe "RoleMenuBoard"`
and `describe "RoleMenuBoard startup reconciliation"`) that stub the
relevant `DiscordApiMock` function to raise, then assert the board process
is still alive (`Process.alive?/1`) and a *different*, subsequently-broadcast
change still renders normally — proving one bad row doesn't jam the rest.

## Files touched

1. `apps/ddbm_discord/lib/ddbm_discord/bounded_call.ex` — new
2. `apps/ddbm_discord/lib/ddbm_discord/application.ex` — add `Task.Supervisor` child
3. `apps/ddbm_discord/lib/ddbm_discord/discord_api/nostrum_api.ex` — wrap every function
4. `apps/ddbm_discord/test/bounded_call_test.exs` — new
5. `apps/ddbm_discord/lib/ddbm_discord/match_board.ex` — Phase 2 rescue
6. `apps/ddbm_discord/lib/ddbm_discord/role_menu_board.ex` — Phase 2 rescue + `require Logger`
7. `apps/ddbm_discord/test/match_board_test.exs` — Phase 2 test case
8. `apps/ddbm_discord/test/role_menu_test.exs` — Phase 2 test case

Not touched, and don't need to be: `DdbmDiscord.DiscordApi`,
`DdbmDiscord.DiscordApiMock`, and every existing caller/test of `DiscordApi`
— the fix is additive at the one production-only seam.

## Verification

**Run only this (fast, offline, no network/localhost needed):**

```
mix test apps/ddbm_discord/test/bounded_call_test.exs
mix test apps/ddbm_discord/test/match_board_test.exs
mix test apps/ddbm_discord/test/role_menu_test.exs
mix test apps/ddbm_discord/test/command_syncer_test.exs
mix test apps/ddbm_discord/test/record_role_reconciler_test.exs
mix format --check-formatted apps/ddbm_discord/lib/ddbm_discord/bounded_call.ex apps/ddbm_discord/lib/ddbm_discord/application.ex apps/ddbm_discord/lib/ddbm_discord/discord_api/nostrum_api.ex apps/ddbm_discord/lib/ddbm_discord/match_board.ex apps/ddbm_discord/lib/ddbm_discord/role_menu_board.ex apps/ddbm_discord/test/bounded_call_test.exs
```

All from the repo root (running tests from an app subdirectory breaks
dotenvy's `.env` lookup). **Do not run `mix precommit`, the full `mix test`
suite, `mix phx.server`, or anything else that starts the app/binds a
port/touches the network** — this repo's dev/runtime config connects to a
real Discord guild whenever `DISCORD_TOKEN` is set, and the full suite is
reserved for the follow-up review pass outside this sandbox. If any check
needs something unavailable in a sandboxed, no-network environment, stop and
list what was skipped rather than working around it.

*(Reserved for the follow-up review pass, not for this run: `mix precommit`
from the repo root; grep `apps/ddbm_discord/lib` for `Nostrum.Api.` to
confirm the only remaining direct call sites are inside `nostrum_api.ex`.)*
