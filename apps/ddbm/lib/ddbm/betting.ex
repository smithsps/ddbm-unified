defmodule Ddbm.Betting do
  @moduledoc """
  Community wagering on matches, with coins escrowed through `Ddbm.Economy`.

  All rules are enforced here (never trust the caller): every money-moving path
  runs in a transaction, debits are balance-checked, and payouts/refunds are
  idempotent via the ledger's `(user_id, reason, ref_id)` unique index (ref =
  bet id) combined with match-state guards.
  """

  import Ecto.Query, warn: false
  alias Ddbm.Repo
  alias Ddbm.Economy
  alias Ddbm.Economy.Config
  alias Ddbm.Admin
  alias Ddbm.Betting.{Match, Bet}
  alias Ddbm.Tokens

  @pubsub Ddbm.PubSub
  @topic "betting"

  ## PubSub

  @doc """
  Subscribes the calling process to betting change notifications. Messages are
  `{:match_changed, match_id, guild_id}`. Both the web UI and the Discord
  `MatchBoard` subscribe so they can refresh in response to actions taken on the
  other side.
  """
  def subscribe do
    Phoenix.PubSub.subscribe(@pubsub, @topic)
  end

  # Best-effort broadcast after a successful, committed change.
  defp notify(match_id, guild_id) do
    Phoenix.PubSub.broadcast(
      @pubsub,
      @topic,
      {:match_changed, match_id, to_string(guild_id)}
    )

    :ok
  end

  ## Queries

  @doc "Gets a match by id (preloading bets), or nil."
  def get_match(id) do
    Match
    |> Repo.get(id)
    |> Repo.preload(:bets)
  end

  @doc "Gets a match by id, raising if missing."
  def get_match!(id), do: Match |> Repo.get!(id) |> Repo.preload(:bets)

  @doc "Lists the bets on a match."
  def list_bets(match_id) do
    Bet
    |> where([b], b.match_id == ^match_id)
    |> Repo.all()
  end

  @doc "Gets a user's bet on a match, or nil."
  def get_user_bet(match_id, user_id) do
    Repo.get_by(Bet, match_id: match_id, user_id: user_id)
  end

  @doc "Lists matches for a guild in the given states, newest first."
  def list_matches(guild_id, states) when is_list(states) do
    Match
    |> where([m], m.guild_id == ^guild_id and m.state in ^states)
    |> order_by([m], desc: m.inserted_at)
    |> Repo.all()
    |> Repo.preload(:bets)
  end

  @doc "Lists open and locked matches for a guild, newest first."
  def list_active_matches(guild_id), do: list_matches(guild_id, ["open", "locked"])

  @doc "The most recent open match for a guild (used as the default bet target)."
  def latest_open_match(guild_id) do
    Match
    |> where([m], m.guild_id == ^to_string(guild_id) and m.state == "open")
    |> order_by([m], desc: m.inserted_at)
    |> limit(1)
    |> Repo.one()
    |> case do
      nil -> nil
      match -> Repo.preload(match, :bets)
    end
  end

  @doc """
  The creator's most recent still-actionable match (open, locked, or pending
  confirmation). Used by Discord commands that act on \"the current match\".
  """
  def latest_manageable_match(guild_id, created_by) do
    Match
    |> where([m], m.guild_id == ^guild_id and m.created_by == ^created_by)
    |> where([m], m.state in ["open", "locked"])
    |> order_by([m], desc: m.inserted_at)
    |> limit(1)
    |> Repo.one()
    |> case do
      nil -> nil
      match -> Repo.preload(match, :bets)
    end
  end

  ## Derived state / helpers

  @doc """
  Returns true if the match is effectively locked for betting: not in `open`
  state, or its `locks_at` has already passed. The auto-lock is a timestamp, not
  a job, so a past `locks_at` counts as locked everywhere.
  """
  def locked?(%Match{state: "open"} = match) do
    DateTime.compare(DateTime.utc_now(), match.locks_at) != :lt
  end

  def locked?(%Match{}), do: true

  @doc """
  Returns true if the match is resolved pending a second party's confirmation
  (resolver had a stake): still `locked`, with `outcome`/`resolved_by` set and
  `confirmed_by` nil.
  """
  def pending_confirmation?(%Match{
        state: "locked",
        outcome: outcome,
        resolved_by: rb,
        confirmed_by: nil
      })
      when not is_nil(outcome) and not is_nil(rb),
      do: true

  def pending_confirmation?(%Match{}), do: false

  @doc "Returns the remaining daily house-stake allowance for a user (coins)."
  def remaining_daily_allowance(user_id) do
    max(0, Config.daily_house_stake_cap() - daily_staked(user_id))
  end

  @doc "Returns whether the given actor may manage (lock/resolve/cancel) the match."
  def can_manage?(%Match{created_by: created_by}, actor) do
    to_string(actor) == to_string(created_by) or Admin.admin?(actor)
  end

  ## Open

  @doc """
  Opens a new match. The creator may have at most
  `max_open_matches_per_creator` matches in `open`/`locked` state.

  Accepts an atom-keyed map with `:guild_id`, `:title`, `:created_by`, optional
  `:subject_discord_id`, and optional `:locks_in_minutes` (default from config).
  """
  def open_match(attrs) do
    created_by = attrs[:created_by]

    if count_active_matches(attrs[:guild_id], created_by) >= Config.max_open_matches_per_creator() do
      {:error, :too_many_open_matches}
    else
      locks_in = attrs[:locks_in_minutes] || Config.default_locks_in_minutes()

      locks_at =
        DateTime.utc_now()
        |> DateTime.add(locks_in * 60, :second)
        |> DateTime.truncate(:second)

      %Match{}
      |> Match.create_changeset(%{
        guild_id: to_string(attrs[:guild_id]),
        title: attrs[:title],
        subject_discord_id: attrs[:subject_discord_id] && to_string(attrs[:subject_discord_id]),
        created_by: to_string(created_by),
        state: "open",
        locks_at: locks_at
      })
      |> Repo.insert()
      |> tap_ok(fn match -> notify(match.id, match.guild_id) end)
    end
  end

  # Runs `fun` for its side effects on the `{:ok, value}` path, returning the
  # original result unchanged.
  defp tap_ok({:ok, value} = result, fun) do
    fun.(value)
    result
  end

  defp tap_ok(other, _fun), do: other

  defp count_active_matches(guild_id, created_by) do
    Match
    |> where([m], m.guild_id == ^to_string(guild_id))
    |> where([m], m.created_by == ^to_string(created_by))
    |> where([m], m.state in ["open", "locked"])
    |> Repo.aggregate(:count)
  end

  ## Place bet

  @doc """
  Places `amount` on `side` for `user_id`. Runs as a single transaction that
  re-checks state, caps, the subject rule, one-bet-per-user, and escrows the
  stake with a balance check.

  Returns `{:ok, bet}` or `{:error, reason}` where reason is one of
  `:locked`, `:invalid_side`, `:invalid_amount`, `:over_match_cap`,
  `:over_daily_cap`, `:subject_must_bet_win`, `:already_bet`,
  `:insufficient_balance`.
  """
  def place_bet(%Match{} = match, user_id, side, amount) do
    user_id = to_string(user_id)
    Economy.ensure_starting_grant(user_id)

    with :ok <- validate_side(side),
         :ok <- validate_amount(amount) do
      Ecto.Multi.new()
      |> Ecto.Multi.run(:match, fn repo, _ -> reload_open_match(repo, match.id) end)
      |> Ecto.Multi.run(:subject_rule, fn _repo, %{match: m} ->
        check_subject_side(m, user_id, side)
      end)
      |> Ecto.Multi.run(:daily_cap, fn repo, _ -> check_daily_cap(repo, user_id, amount) end)
      |> Ecto.Multi.insert(
        :bet,
        Bet.create_changeset(%Bet{}, %{
          match_id: match.id,
          user_id: user_id,
          side: side,
          amount: amount,
          status: "active"
        })
      )
      |> Ecto.Multi.run(:stake, fn repo, %{bet: bet} ->
        Economy.debit_within(repo, user_id, amount, "bet_stake", to_string(bet.id))
      end)
      |> Repo.transaction()
      |> normalize_place_bet_result()
      |> tap_ok(fn bet -> notify(bet.match_id, match.guild_id) end)
    end
  end

  defp validate_side(side) when side in ["win", "lose"], do: :ok
  defp validate_side(_), do: {:error, :invalid_side}

  defp validate_amount(amount) when is_integer(amount) and amount > 0 do
    if amount <= Config.house_match_cap(), do: :ok, else: {:error, :over_match_cap}
  end

  defp validate_amount(_), do: {:error, :invalid_amount}

  defp reload_open_match(repo, match_id) do
    case repo.get(Match, match_id) do
      nil -> {:error, :not_found}
      %Match{state: "open"} = m -> if locked?(m), do: {:error, :locked}, else: {:ok, m}
      %Match{} -> {:error, :locked}
    end
  end

  defp check_subject_side(%Match{subject_discord_id: subject}, user_id, side) do
    cond do
      is_nil(subject) -> {:ok, :ok}
      to_string(subject) != user_id -> {:ok, :ok}
      side == "win" -> {:ok, :ok}
      true -> {:error, :subject_must_bet_win}
    end
  end

  defp check_daily_cap(repo, user_id, amount) do
    staked = daily_staked(user_id, repo)

    if staked + amount <= Config.daily_house_stake_cap() do
      {:ok, staked}
    else
      {:error, :over_daily_cap}
    end
  end

  @doc """
  Total coins a user has staked (non-refunded bet amounts) since the start of the
  current economy-day. Positive number.
  """
  def daily_staked(user_id, repo \\ Repo) do
    day_start = Tokens.beginning_of_day()

    Bet
    |> where([b], b.user_id == ^to_string(user_id))
    |> where([b], b.status != "refunded")
    |> where([b], b.inserted_at >= ^day_start)
    |> repo.aggregate(:sum, :amount)
    |> Kernel.||(0)
  end

  defp normalize_place_bet_result({:ok, %{bet: bet}}), do: {:ok, bet}

  defp normalize_place_bet_result({:error, :bet, %Ecto.Changeset{} = cs, _}) do
    if Enum.any?(cs.errors, fn {_f, {_m, opts}} -> opts[:constraint] == :unique end) do
      {:error, :already_bet}
    else
      {:error, cs}
    end
  end

  defp normalize_place_bet_result({:error, _step, reason, _changes}), do: {:error, reason}

  ## Lock

  @doc "Transitions an open match to locked. Actor must be creator or admin."
  def lock_match(%Match{} = match, actor) do
    cond do
      not can_manage?(match, actor) ->
        {:error, :unauthorized}

      match.state != "open" ->
        {:error, :not_open}

      true ->
        match
        |> Match.state_changeset(%{state: "locked"})
        |> Repo.update()
        |> tap_ok(fn m -> notify(m.id, m.guild_id) end)
    end
  end

  @doc """
  Locks every match whose `locks_at` has passed while still `open` (the
  timestamp-based auto-lock, run from a periodic job). Returns the list of
  matches that were locked and broadcasts each so its embed flips to yellow.
  """
  def auto_lock_due_matches(now \\ DateTime.utc_now()) do
    due =
      Match
      |> where([m], m.state == "open" and m.locks_at <= ^now)
      |> Repo.all()

    Enum.flat_map(due, fn match ->
      case match |> Match.state_changeset(%{state: "locked"}) |> Repo.update() do
        {:ok, locked} ->
          notify(locked.id, locked.guild_id)
          [locked]

        _ ->
          []
      end
    end)
  end

  ## Resolve / confirm

  @doc """
  Resolves a match with `outcome` (`\"win\"` or `\"lose\"`). Actor must be creator
  or admin, and the match must be `open` or `locked`.

  If the actor has a bet on the match, the resolution is held pending
  confirmation: `outcome` + `resolved_by` are stored, the match becomes `locked`,
  and no payout happens until `confirm_resolution/2`. Otherwise winners are paid
  immediately.

  Returns `{:ok, :pending_confirmation, match}`, `{:ok, :resolved, match}`, or
  `{:error, reason}`.
  """
  def resolve_match(%Match{} = match, outcome, actor) do
    actor = to_string(actor)

    cond do
      outcome not in ["win", "lose"] ->
        {:error, :invalid_outcome}

      not can_manage?(match, actor) ->
        {:error, :unauthorized}

      match.state not in ["open", "locked"] ->
        {:error, :not_resolvable}

      resolver_has_stake?(match.id, actor) ->
        # Hold pending a second party's confirmation.
        match
        |> Match.state_changeset(%{
          state: "locked",
          outcome: outcome,
          resolved_by: actor,
          confirmed_by: nil
        })
        |> Repo.update()
        |> case do
          {:ok, updated} ->
            notify(updated.id, updated.guild_id)
            {:ok, :pending_confirmation, updated}

          error ->
            error
        end

      true ->
        pay_out(match, outcome, actor, nil)
    end
  end

  @doc """
  Confirms a pending resolution and pays out. The confirmer must be a *different*
  bettor than the resolver, or an admin (and not the resolver). Returns
  `{:ok, :resolved, match}` or `{:error, reason}`.
  """
  def confirm_resolution(%Match{} = match, confirmer) do
    confirmer = to_string(confirmer)

    cond do
      not pending_confirmation?(match) ->
        {:error, :not_pending}

      confirmer == to_string(match.resolved_by) ->
        {:error, :cannot_self_confirm}

      not (Admin.admin?(confirmer) or resolver_has_stake?(match.id, confirmer)) ->
        {:error, :unauthorized}

      true ->
        pay_out(match, match.outcome, match.resolved_by, confirmer)
    end
  end

  defp resolver_has_stake?(match_id, user_id) do
    Bet
    |> where([b], b.match_id == ^match_id and b.user_id == ^to_string(user_id))
    |> Repo.exists?()
  end

  # Runs the whole resolution in one transaction: re-guard state, compute
  # payouts, update the match, pay winners, mark losers. Idempotent by state
  # guard + the ledger unique index (ref = bet id).
  defp pay_out(%Match{} = match, outcome, resolved_by, confirmed_by) do
    Repo.transaction(fn ->
      m = Repo.get!(Match, match.id)

      if m.state not in ["open", "locked"] do
        Repo.rollback(:not_resolvable)
      end

      bets = list_bets(m.id)
      %{winners: winners, losers: losers} = compute_payouts(bets, outcome)

      {:ok, updated} =
        m
        |> Match.state_changeset(%{
          state: "resolved",
          outcome: outcome,
          resolved_by: to_string(resolved_by),
          confirmed_by: confirmed_by && to_string(confirmed_by)
        })
        |> Repo.update()

      Enum.each(winners, fn %{bet: bet, winnings: winnings, total: total} ->
        case Economy.credit(bet.user_id, total, "bet_payout", to_string(bet.id)) do
          {:ok, _entry} -> :ok
          {:error, reason} -> Repo.rollback({:payout_failed, reason})
        end

        {:ok, _} =
          bet |> Bet.status_changeset(%{status: "won", payout: winnings}) |> Repo.update()
      end)

      Enum.each(losers, fn bet ->
        {:ok, _} = bet |> Bet.status_changeset(%{status: "lost", payout: 0}) |> Repo.update()
      end)

      {:resolved, updated}
    end)
    |> case do
      {:ok, {:resolved, updated}} ->
        notify(updated.id, updated.guild_id)
        {:ok, :resolved, updated}

      {:error, reason} ->
        {:error, reason}
    end
  end

  @doc """
  Pure payout computation. Given a list of bets (each with `:side`, `:amount`,
  `:user_id`, and `:id`) and the winning `outcome`, returns
  `%{winners: [%{bet:, winnings:, total:}], losers: [bet], winning_stakes:,
  losing_stakes:, allowed_winnings:}`.

  - `winning_stakes` = sum of stakes on the winning side.
  - `losing_stakes` = sum of stakes on the losing side.
  - `allowed_winnings = min(winning_stakes, losing_stakes + match_exposure_cap)`.
  - Per winner: `winnings = floor(stake * allowed_winnings / winning_stakes)`;
    `total = stake + winnings` (indivisible remainders are simply not minted).
  - No winners: everyone is a loser (stakes stay burned).
  """
  def compute_payouts(bets, outcome) do
    {winners, losers} = Enum.split_with(bets, &(&1.side == outcome))
    winning_stakes = winners |> Enum.map(& &1.amount) |> Enum.sum()
    losing_stakes = losers |> Enum.map(& &1.amount) |> Enum.sum()

    if winning_stakes == 0 do
      %{
        winners: [],
        losers: losers,
        winning_stakes: 0,
        losing_stakes: losing_stakes,
        allowed_winnings: 0
      }
    else
      allowed_winnings = min(winning_stakes, losing_stakes + Config.match_exposure_cap())

      winner_payouts =
        Enum.map(winners, fn bet ->
          winnings = div(bet.amount * allowed_winnings, winning_stakes)
          %{bet: bet, winnings: winnings, total: bet.amount + winnings}
        end)

      %{
        winners: winner_payouts,
        losers: losers,
        winning_stakes: winning_stakes,
        losing_stakes: losing_stakes,
        allowed_winnings: allowed_winnings
      }
    end
  end

  ## Cancel

  @doc """
  Cancels a pre-resolved match (creator or admin) and refunds every active bet
  (`bet_refund` ledger entry, status `refunded`). Returns `{:ok, match}` or
  `{:error, reason}`.
  """
  def cancel_match(%Match{} = match, actor) do
    cond do
      not can_manage?(match, actor) ->
        {:error, :unauthorized}

      match.state not in ["open", "locked"] ->
        {:error, :not_cancelable}

      true ->
        Repo.transaction(fn ->
          m = Repo.get!(Match, match.id)

          if m.state not in ["open", "locked"] do
            Repo.rollback(:not_cancelable)
          end

          bets = list_bets(m.id)

          Enum.each(bets, fn bet ->
            if bet.status == "active" do
              case Economy.credit(bet.user_id, bet.amount, "bet_refund", to_string(bet.id)) do
                {:ok, _} -> :ok
                {:error, reason} -> Repo.rollback({:refund_failed, reason})
              end

              {:ok, _} = bet |> Bet.status_changeset(%{status: "refunded"}) |> Repo.update()
            end
          end)

          {:ok, updated} = m |> Match.state_changeset(%{state: "canceled"}) |> Repo.update()
          updated
        end)
        |> tap_ok(fn m -> notify(m.id, m.guild_id) end)
    end
  end

  ## Discord message bookkeeping

  @doc "Stores the Discord message/thread ids for a match's live embed."
  def set_discord_message(%Match{} = match, attrs) do
    match |> Match.discord_changeset(attrs) |> Repo.update()
  end
end
