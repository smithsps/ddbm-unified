defmodule Ddbm.Economy do
  @moduledoc """
  The coin economy: a signed, append-only ledger plus the faucets that feed it
  (starting grant, daily claim, stream rewards).

  All money movement goes through this context. Debits are balance-checked in
  the same transaction that inserts the ledger entry, and the unique index on
  `(user_id, reason, ref_id)` makes grants, claims, rewards, payouts and refunds
  idempotent.

  `user_id` is the Discord id string, consistent with `Ddbm.Tokens`.
  """

  import Ecto.Query, warn: false
  alias Ecto.Multi
  alias Ddbm.Repo
  alias Ddbm.Economy.{Config, LedgerEntry}
  alias Ddbm.Discord.StreamSession
  alias Ddbm.Tokens

  @grant_ref "grant"

  ## Balance

  @doc """
  Returns a user's coin balance (`sum(amount)`), or 0 when they have no entries.
  """
  @spec balance(String.t()) :: integer()
  def balance(user_id) do
    user_id = to_string(user_id)

    LedgerEntry
    |> where([e], e.user_id == ^user_id)
    |> Repo.aggregate(:sum, :amount)
    |> Kernel.||(0)
  end

  ## Administration

  @doc """
  Applies a signed, nonzero admin adjustment and records who performed it.

  Negative adjustments are rejected when they would make the member's balance
  negative. The balance check, ledger insert and resulting-balance read all run
  in one transaction.
  """
  @spec admin_adjust(String.t() | integer(), integer(), String.t() | integer(), String.t() | nil) ::
          {:ok, LedgerEntry.t(), integer()}
          | {:error, :insufficient_balance | Ecto.Changeset.t()}
  def admin_adjust(user_id, amount, actor_id, note \\ nil) do
    attrs = %{
      user_id: normalize_id(user_id),
      amount: amount,
      reason: "admin_adjust",
      ref_id: nil,
      actor_id: normalize_id(actor_id),
      note: normalize_note(note)
    }

    Multi.new()
    |> Multi.run(:adjustment, fn repo, _changes -> admin_adjust_within(repo, attrs) end)
    |> Multi.run(:new_balance, fn repo, %{adjustment: entry} ->
      {:ok, balance_within(repo, entry.user_id)}
    end)
    |> Repo.transaction()
    |> case do
      {:ok, %{adjustment: entry, new_balance: new_balance}} ->
        {:ok, entry, new_balance}

      {:error, :adjustment, reason, _changes} ->
        {:error, reason}
    end
  end

  @doc "Returns the most recent admin adjustments, newest first."
  @spec list_admin_adjustments(non_neg_integer()) :: [LedgerEntry.t()]
  def list_admin_adjustments(limit \\ 50) do
    limit = if is_integer(limit), do: limit |> max(0) |> min(200), else: 50

    LedgerEntry
    |> where([e], e.reason == "admin_adjust")
    |> order_by([e], desc: e.inserted_at, desc: e.id)
    |> limit(^limit)
    |> Repo.all()
  end

  ## Overflow pool

  @doc """
  The ledger pseudo-user holding a guild's pari-mutuel overflow pool. Pool
  entries reuse the normal ledger (reasons `pool_deposit`/`pool_withdrawal`,
  ref `\"match:<id>\"`), so they are auditable and idempotent per match.
  """
  @spec pool_user_id(String.t() | integer()) :: String.t()
  def pool_user_id(guild_id), do: "pool:" <> to_string(guild_id)

  @doc """
  Returns a guild's overflow-pool balance. Pass a `repo` (default `Ddbm.Repo`)
  so callers inside a transaction (bet payout) read through the transaction's
  connection.
  """
  @spec pool_balance(String.t() | integer(), Ecto.Repo.t()) :: integer()
  def pool_balance(guild_id, repo \\ Repo) do
    user_id = pool_user_id(guild_id)

    LedgerEntry
    |> where([e], e.user_id == ^user_id)
    |> repo.aggregate(:sum, :amount)
    |> Kernel.||(0)
  end

  ## Building blocks

  @doc """
  Credits `amount` (positive) to a user. Returns `{:ok, entry}` or
  `{:error, changeset}` (including a unique-constraint error on a duplicate
  `(user_id, reason, ref_id)`).
  """
  @spec credit(String.t(), pos_integer(), String.t(), String.t() | nil) ::
          {:ok, LedgerEntry.t()} | {:error, Ecto.Changeset.t()}
  def credit(user_id, amount, reason, ref_id) when is_integer(amount) and amount > 0 do
    insert_entry(%{user_id: user_id, amount: amount, reason: reason, ref_id: ref_id})
  end

  @doc """
  Debits `amount` (positive magnitude) from a user, checking the balance in the
  same transaction. Returns `{:ok, entry}` or `{:error, :insufficient_balance}`
  or `{:error, changeset}`.
  """
  @spec debit(String.t(), pos_integer(), String.t(), String.t() | nil) ::
          {:ok, LedgerEntry.t()} | {:error, :insufficient_balance | Ecto.Changeset.t()}
  def debit(user_id, amount, reason, ref_id) when is_integer(amount) and amount > 0 do
    Multi.new()
    |> multi_debit(:debit, user_id, amount, reason, ref_id)
    |> Repo.transaction()
    |> case do
      {:ok, %{debit: entry}} -> {:ok, entry}
      {:error, :debit, reason, _changes} -> {:error, reason}
    end
  end

  @doc """
  Adds a balance-checked debit to an `Ecto.Multi` under `name`. The step fails
  with `:insufficient_balance` if the user cannot cover `amount`, or with the
  insert changeset on any other problem. Use this to compose debits (e.g. bet
  escrow) into a larger transaction.
  """
  @spec multi_debit(
          Multi.t(),
          Multi.name(),
          String.t(),
          pos_integer(),
          String.t(),
          String.t() | nil
        ) ::
          Multi.t()
  def multi_debit(multi, name, user_id, amount, reason, ref_id)
      when is_integer(amount) and amount > 0 do
    Multi.run(multi, name, fn repo, _changes ->
      debit_within(repo, user_id, amount, reason, ref_id)
    end)
  end

  @doc """
  Performs a balance-checked debit using the given `repo`, for use inside an
  existing transaction (e.g. an `Ecto.Multi.run/3` step where the ref depends on
  a value produced earlier in the transaction, such as a freshly-inserted bet
  id). Returns `{:ok, entry}` or `{:error, :insufficient_balance}` or
  `{:error, changeset}`.
  """
  @spec debit_within(Ecto.Repo.t(), String.t(), pos_integer(), String.t(), String.t() | nil) ::
          {:ok, LedgerEntry.t()} | {:error, :insufficient_balance | Ecto.Changeset.t()}
  def debit_within(repo, user_id, amount, reason, ref_id)
      when is_integer(amount) and amount > 0 do
    current =
      LedgerEntry
      |> where([e], e.user_id == ^user_id)
      |> repo.aggregate(:sum, :amount)
      |> Kernel.||(0)

    if current >= amount do
      %LedgerEntry{}
      |> LedgerEntry.changeset(%{
        user_id: user_id,
        amount: -amount,
        reason: reason,
        ref_id: ref_id
      })
      |> repo.insert()
    else
      {:error, :insufficient_balance}
    end
  end

  @doc """
  Adds a credit to an `Ecto.Multi` under `name`. Use this to compose payouts and
  refunds into a resolution transaction.
  """
  @spec multi_credit(
          Multi.t(),
          Multi.name(),
          String.t(),
          pos_integer(),
          String.t(),
          String.t() | nil
        ) ::
          Multi.t()
  def multi_credit(multi, name, user_id, amount, reason, ref_id)
      when is_integer(amount) and amount > 0 do
    Multi.insert(
      multi,
      name,
      LedgerEntry.changeset(%LedgerEntry{}, %{
        user_id: user_id,
        amount: amount,
        reason: reason,
        ref_id: ref_id
      })
    )
  end

  ## Faucets

  @doc """
  Grants the starting balance to a user, once. Idempotent: safe to call on every
  OAuth login and lazily from `/daily` and bet placement for Discord-only users.

  Returns `{:ok, entry}` on the first grant and `{:ok, :already_granted}`
  afterwards.
  """
  @spec ensure_starting_grant(String.t()) ::
          {:ok, LedgerEntry.t()} | {:ok, :already_granted} | {:error, Ecto.Changeset.t()}
  def ensure_starting_grant(user_id) do
    case credit(user_id, Config.starting_grant(), "starting_grant", @grant_ref) do
      {:ok, entry} ->
        {:ok, entry}

      {:error, %Ecto.Changeset{} = changeset} ->
        if unique_conflict?(changeset), do: {:ok, :already_granted}, else: {:error, changeset}
    end
  end

  @doc """
  Claims the daily coin allowance, keyed to the current economy-day
  (`Tokens.beginning_of_day/1`). Returns `{:ok, entry}` or
  `{:error, :already_claimed}`.

  Lazily ensures the starting grant first, so Discord-only users get their grant
  the first time they claim.
  """
  @spec claim_daily(String.t()) :: {:ok, LedgerEntry.t()} | {:error, :already_claimed}
  def claim_daily(user_id) do
    ensure_starting_grant(user_id)
    ref = day_ref(DateTime.utc_now())

    case credit(user_id, Config.daily_claim(), "daily_claim", ref) do
      {:ok, entry} ->
        {:ok, entry}

      {:error, %Ecto.Changeset{} = changeset} ->
        if unique_conflict?(changeset),
          do: {:error, :already_claimed},
          else: {:error, changeset}
    end
  end

  @doc """
  Returns whether the user has already claimed their daily allowance today.
  """
  @spec daily_claimed?(String.t()) :: boolean()
  def daily_claimed?(user_id) do
    ref = day_ref(DateTime.utc_now())

    LedgerEntry
    |> where([e], e.user_id == ^user_id and e.reason == "daily_claim" and e.ref_id == ^ref)
    |> Repo.exists?()
  end

  @doc """
  Awards the stream-time reward for a closed session. Idempotent per session
  (ref = session id). Nothing is awarded if the session is shorter than
  `stream_minimum_seconds`. The reward is
  `div(duration_seconds, 900) * stream_reward_per_15_min`, clamped so the user's
  total `stream_reward` for the economy-day does not exceed
  `stream_reward_daily_cap`.

  Returns `{:ok, entry}` when coins were minted, or `{:ok, atom}` describing why
  nothing was minted (`:below_minimum`, `:no_full_interval`, `:capped`,
  `:already_awarded`, `:session_open`).
  """
  @spec award_stream_reward(StreamSession.t()) ::
          {:ok, LedgerEntry.t()}
          | {:ok, :below_minimum | :no_full_interval | :capped | :already_awarded | :session_open}
  def award_stream_reward(%StreamSession{ended_at: nil}), do: {:ok, :session_open}

  def award_stream_reward(%StreamSession{} = session) do
    user_id = session.discord_id
    ref = to_string(session.id)
    duration = DateTime.diff(session.ended_at, session.started_at, :second)

    cond do
      duration < Config.stream_minimum_seconds() ->
        {:ok, :below_minimum}

      true ->
        raw = div(duration, 900) * Config.stream_reward_per_15_min()
        awarded_today = stream_reward_awarded_today(user_id, session.ended_at)
        remaining = Config.stream_reward_daily_cap() - awarded_today
        reward = raw |> min(remaining) |> max(0)

        cond do
          raw == 0 ->
            # Past the minimum duration but under one full 15-minute block.
            {:ok, :no_full_interval}

          reward <= 0 ->
            {:ok, :capped}

          true ->
            case credit(user_id, reward, "stream_reward", ref) do
              {:ok, entry} ->
                {:ok, entry}

              {:error, %Ecto.Changeset{} = changeset} ->
                if unique_conflict?(changeset),
                  do: {:ok, :already_awarded},
                  else: {:error, changeset}
            end
        end
    end
  end

  ## Leaderboard / reporting

  @doc """
  Returns the coin balance ranking as a list of `%{user_id, balance}` maps,
  highest first (top `:limit`, default 100).
  """
  def coin_leaderboard(opts \\ []) do
    limit = Keyword.get(opts, :limit, 100)

    LedgerEntry
    |> where([e], not like(e.user_id, "pool:%"))
    |> group_by([e], e.user_id)
    |> select([e], %{user_id: e.user_id, balance: sum(e.amount)})
    |> order_by([e], desc: sum(e.amount))
    |> limit(^limit)
    |> Repo.all()
  end

  @doc """
  Returns a `%{user_id => profit_loss}` map of net betting profit/loss per user,
  summing the `bet_stake` (negative), `bet_payout`, and `bet_refund` entries.
  """
  def betting_pl_by_user do
    LedgerEntry
    |> where([e], e.reason in ["bet_stake", "bet_payout", "bet_refund"])
    |> where([e], not like(e.user_id, "pool:%"))
    |> group_by([e], e.user_id)
    |> select([e], {e.user_id, sum(e.amount)})
    |> Repo.all()
    |> Map.new()
  end

  ## Helpers

  @doc """
  Returns the economy-day ref string (ISO date of `Tokens.beginning_of_day/1`).
  """
  @spec day_ref(DateTime.t()) :: String.t()
  def day_ref(now) do
    now
    |> Tokens.beginning_of_day()
    |> DateTime.to_date()
    |> Date.to_iso8601()
  end

  defp stream_reward_awarded_today(user_id, at) do
    day_start = Tokens.beginning_of_day(at)

    LedgerEntry
    |> where([e], e.user_id == ^user_id and e.reason == "stream_reward")
    |> where([e], e.inserted_at >= ^day_start)
    |> Repo.aggregate(:sum, :amount)
    |> Kernel.||(0)
  end

  defp admin_adjust_within(repo, attrs) do
    changeset =
      %LedgerEntry{}
      |> LedgerEntry.changeset(attrs)
      |> Ecto.Changeset.validate_required([:actor_id])

    amount = Ecto.Changeset.get_field(changeset, :amount)
    user_id = Ecto.Changeset.get_field(changeset, :user_id)

    cond do
      not changeset.valid? ->
        {:error, changeset}

      amount < 0 and balance_within(repo, user_id) + amount < 0 ->
        {:error, :insufficient_balance}

      true ->
        repo.insert(changeset)
    end
  end

  defp balance_within(repo, user_id) do
    LedgerEntry
    |> where([e], e.user_id == ^user_id)
    |> repo.aggregate(:sum, :amount)
    |> Kernel.||(0)
  end

  defp normalize_id(nil), do: ""
  defp normalize_id(id), do: id |> to_string() |> String.trim()

  defp normalize_note(nil), do: nil

  defp normalize_note(note) do
    case note |> to_string() |> String.trim() do
      "" -> nil
      trimmed -> trimmed
    end
  end

  defp insert_entry(attrs) do
    %LedgerEntry{}
    |> LedgerEntry.changeset(attrs)
    |> Repo.insert()
  end

  defp unique_conflict?(%Ecto.Changeset{errors: errors}) do
    Enum.any?(errors, fn {_field, {_msg, opts}} -> opts[:constraint] == :unique end)
  end
end
