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
  alias Ddbm.Betting.{Match, MatchSubject, Bet, Settlement}

  @pubsub Ddbm.PubSub
  @topic "betting"

  ## PubSub

  @doc """
  Subscribes the calling process to betting change notifications. Messages are
  `{:match_changed, match_id, guild_id}` and `{:betting_notice, guild_id, text}`
  (a human-readable notice for the Discord betting channel). Both the web UI
  and the Discord `MatchBoard` subscribe so they can refresh in response to
  actions taken on the other side.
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

  # Broadcasts a free-form notice for the Discord betting channel.
  defp broadcast_notice(guild_id, text) do
    Phoenix.PubSub.broadcast(@pubsub, @topic, {:betting_notice, to_string(guild_id), text})
    :ok
  end

  ## Queries

  @doc "Gets a match by id (preloading bets and represented subjects), or nil."
  def get_match(id) do
    Match
    |> Repo.get(id)
    |> Repo.preload([:bets, :subjects])
  end

  @doc "Gets a match only when it belongs to the supplied guild."
  def get_match(id, guild_id) do
    Match
    |> Repo.get_by(id: id, guild_id: to_string(guild_id))
    |> Repo.preload([:bets, :subjects])
  end

  @doc "Gets a match by id, raising if missing."
  def get_match!(id), do: Match |> Repo.get!(id) |> Repo.preload([:bets, :subjects])

  @doc "Lists the bets on a match."
  def list_bets(match_id) do
    Bet
    |> where([b], b.match_id == ^match_id)
    |> Repo.all()
  end

  @doc "Gets a user's bet on a match, or nil."
  def get_user_bet(match_id, user_id) do
    Repo.get_by(Bet, match_id: match_id, user_id: to_string(user_id))
  end

  @doc "Lists matches for a guild in the given states, newest first."
  def list_matches(guild_id, states) when is_list(states) do
    Match
    |> where([m], m.guild_id == ^guild_id and m.state in ^states)
    |> order_by([m], desc: m.inserted_at)
    |> Repo.all()
    |> Repo.preload([:bets, :subjects])
  end

  @doc "Lists open and locked matches for a guild, newest first."
  def list_active_matches(guild_id), do: list_matches(guild_id, ["open", "locked"])

  @doc "Lists a user's active escrowed bets for open or locked guild matches."
  def list_user_active_bets(guild_id, user_id) do
    Bet
    |> join(:inner, [b], m in assoc(b, :match))
    |> where([b, m], b.user_id == ^to_string(user_id))
    |> where([b, m], b.status == "active" and m.guild_id == ^to_string(guild_id))
    |> where([_b, m], m.state in ["open", "locked"])
    |> order_by([b, _m], desc: b.inserted_at)
    |> preload([_b, m], match: {m, :bets})
    |> Repo.all()
  end

  @doc "Returns a map of match id to the user's bet for the supplied matches."
  def user_bets_by_match(user_id, match_ids) when is_list(match_ids) do
    Bet
    |> where([b], b.user_id == ^to_string(user_id) and b.match_id in ^match_ids)
    |> Repo.all()
    |> Map.new(&{&1.match_id, &1})
  end

  @doc "The most recent open match for a guild (used as the default bet target)."
  def latest_open_match(guild_id) do
    Match
    |> where([m], m.guild_id == ^to_string(guild_id) and m.state == "open")
    |> order_by([m], desc: m.inserted_at)
    |> limit(1)
    |> Repo.one()
    |> case do
      nil -> nil
      match -> Repo.preload(match, [:bets, :subjects])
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
      match -> Repo.preload(match, [:bets, :subjects])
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

  @doc "Returns whether the given actor may manage (lock/resolve/cancel) the match."
  def can_manage?(%Match{created_by: created_by}, actor) do
    to_string(actor) == to_string(created_by) or Admin.admin?(actor)
  end

  @doc "Returns every Discord subject represented by a market, including legacy matches."
  def subject_discord_ids(%Match{} = match) do
    ids =
      case match.subjects do
        %Ecto.Association.NotLoaded{} -> []
        subjects when is_list(subjects) -> Enum.map(subjects, & &1.discord_user_id)
      end

    case ids do
      [] -> if(match.subject_discord_id, do: [match.subject_discord_id], else: [])
      _ -> Enum.uniq(ids)
    end
  end

  @doc "Display label for a side of this match (falls back to WIN/LOSE)."
  def side_label(%Match{} = match, "win"), do: match.option_win_label || "WIN"
  def side_label(%Match{} = match, "lose"), do: match.option_lose_label || "LOSE"

  @doc "Returns {outcome, count} for the sole subject's current run of identical resolved-League outcomes, or nil."
  def subject_streak(guild_id, discord_user_id) do
    guild_id = to_string(guild_id)
    id = to_string(discord_user_id)

    subject_match_ids =
      from(s in MatchSubject, where: s.discord_user_id == ^id, select: s.match_id)

    outcomes =
      Match
      |> where([m], m.guild_id == ^guild_id and m.type == "league" and m.state == "resolved")
      |> where([m], not is_nil(m.outcome))
      |> where([m], m.subject_discord_id == ^id or m.id in subquery(subject_match_ids))
      |> order_by([m], desc: m.inserted_at)
      |> limit(30)
      |> select([m], m.outcome)
      |> Repo.all()

    case outcomes do
      [first | _] = list -> {first, length(Enum.take_while(list, &(&1 == first)))}
      [] -> nil
    end
  end

  @doc "Returns the configured streak payout multiplier in basis points for a streak count."
  def streak_multiplier_bps(count) when is_integer(count) do
    threshold = Config.streak_threshold()

    if count >= threshold do
      extra = count - threshold

      min(
        Config.streak_base_multiplier_bps() + extra * Config.streak_multiplier_step_bps(),
        Config.streak_max_multiplier_bps()
      )
    else
      1000
    end
  end

  @doc """
  Approximate total-return multiplier for a new bet on `side`, in basis points
  (1000 = 1.0×), for display. Returns nil when either side has no stakes yet.
  Approximation: ignores per-bettor caps/house floors; applies the streak bonus
  and the market's max_payout_multiple cap to the winnings portion.
  """
  def implied_multiplier_bps(%Match{} = match, side) when side in ["win", "lose"] do
    totals =
      Enum.reduce(match.bets || [], %{"win" => 0, "lose" => 0}, fn bet, totals ->
        Map.update!(totals, bet.side, &(&1 + bet.amount))
      end)

    side_total = Map.fetch!(totals, side)
    opposite_total = Map.fetch!(totals, opposite_side(side))

    if side_total == 0 or opposite_total == 0 do
      nil
    else
      winnings_bps = div(opposite_total * 1000, side_total)

      winnings_bps =
        case streak_opts(match) do
          {bonus_side, bps} when bonus_side == side -> div(winnings_bps * bps, 1000)
          _ -> winnings_bps
        end

      max_winnings_bps = (match.max_payout_multiple || Config.max_payout_multiple()) * 1000
      1000 + min(winnings_bps, max_winnings_bps)
    end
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
    type = attrs[:type] || "prop"

    cond do
      type not in Match.types() ->
        {:error, :invalid_type}

      count_active_matches(attrs[:guild_id], created_by) >= Config.max_open_matches_per_creator() ->
        {:error, :too_many_open_matches}

      true ->
        with {:ok, labels} <- label_attrs(type, attrs),
             {:ok, tracking} <- tracking_attrs(type, attrs),
             {:ok, locks_in} <- match_locks_in(attrs, tracking) do
          locks_at =
            DateTime.utc_now()
            |> DateTime.add(locks_in * 60, :second)
            |> DateTime.truncate(:second)

          subject_ids =
            if type == "league", do: [to_string(attrs[:subject_discord_id])], else: []

          match_attrs =
            Map.merge(
              %{
                guild_id: to_string(attrs[:guild_id]),
                title: match_title(type, attrs),
                subject_discord_id:
                  attrs[:subject_discord_id] && to_string(attrs[:subject_discord_id]),
                created_by: to_string(created_by),
                state: "open",
                locks_at: locks_at,
                auto_status: tracking.auto_status,
                type: type,
                option_win_label: labels.win,
                option_lose_label: labels.lose,
                house_match_per_person: Config.house_match_per_person(),
                max_payout_multiple: Config.max_payout_multiple()
              },
              streak_attrs(attrs[:guild_id], subject_ids)
            )

          %Match{}
          |> Match.create_changeset(match_attrs)
          |> Repo.insert()
          |> tap_ok(fn match -> notify(match.id, match.guild_id) end)
        end
    end
  end

  defp tracking_attrs("league", attrs) do
    case {attrs[:subject_discord_id], Ddbm.Riot.integration_available?()} do
      {nil, _} ->
        {:error, :tracking_requires_subject}

      {_, false} ->
        {:error, :riot_unavailable}

      {subject_id, true} ->
        case Ddbm.Riot.get_link_by_discord_id(subject_id) do
          nil ->
            {:error, :subject_not_linked}

          %{enabled: false} ->
            {:error, :subject_not_linked}

          link ->
            if link.accounts == [] do
              {:error, :subject_has_no_puuids}
            else
              {:ok, %{auto_status: "searching", tracked?: true}}
            end
        end
    end
  end

  defp tracking_attrs("prop", _attrs), do: {:ok, %{auto_status: nil, tracked?: false}}

  defp label_attrs("league", attrs) do
    if present?(attrs[:option_win_label]) or present?(attrs[:option_lose_label]),
      do: {:error, :labels_not_allowed},
      else: {:ok, %{win: nil, lose: nil}}
  end

  defp label_attrs("prop", attrs) do
    win = trimmed(attrs[:option_win_label])
    lose = trimmed(attrs[:option_lose_label])

    cond do
      is_nil(win) and is_nil(lose) -> {:ok, %{win: "YES", lose: "NO"}}
      is_nil(win) or is_nil(lose) -> {:error, :invalid_labels}
      String.downcase(win) == String.downcase(lose) -> {:error, :invalid_labels}
      true -> {:ok, %{win: win, lose: lose}}
    end
  end

  defp match_title("league", attrs) do
    trimmed(attrs[:title]) ||
      "#{Ddbm.Discord.get_display_name(attrs[:subject_discord_id], attrs[:guild_id]) || "User #{attrs[:subject_discord_id]}"}'s next game"
  end

  defp match_title("prop", attrs), do: trimmed(attrs[:title])

  defp trimmed(value) when is_binary(value),
    do: String.trim(value) |> then(&if(&1 == "", do: nil, else: &1))

  defp trimmed(_), do: nil
  defp present?(value), do: not is_nil(trimmed(value))

  defp match_locks_in(attrs, %{tracked?: true}) do
    locks_in = attrs[:locks_in_minutes] || Config.tracked_lock_deadline_minutes()

    if is_integer(locks_in) and locks_in >= 0 and
         locks_in <= Config.tracked_lock_deadline_minutes() do
      {:ok, locks_in}
    else
      {:error, :tracked_lock_too_late}
    end
  end

  defp match_locks_in(attrs, _tracking) do
    locks_in =
      case attrs[:locks_in_minutes] do
        nil -> Config.default_locks_in_minutes()
        value -> value
      end

    if is_integer(locks_in) and locks_in >= 0,
      do: {:ok, locks_in},
      else: {:error, :invalid_lock_duration}
  end

  @doc """
  Opens an auto-betting match for a detected Riot game. Like `open_match/1`
  but with no per-creator cap: `created_by` is `"system"`, `auto` is true, and
  the authoritative Riot start and lock timestamps are stored.

  Accepts an atom-keyed map with `:guild_id`, `:title`, `:riot_game_id`,
  optional `:riot_platform_id`, `:riot_match_id`, `:subject_discord_id`, and
  `:locks_in_minutes`.

  Returns `{:ok, match}`, or `{:error, :duplicate_game}` when a match for this
  `riot_game_id` already exists (the partial unique index makes the worker
  idempotent across ticks).
  """
  def open_auto_match(%{locks_at: %DateTime{} = locks_at} = attrs) do
    subject_ids =
      case attrs[:subjects] do
        subjects when is_list(subjects) and subjects != [] ->
          subjects |> Enum.map(& &1.discord_user_id) |> Enum.uniq()

        _ ->
          [attrs[:subject_discord_id]]
      end

    match_attrs =
      Map.merge(
        %{
          guild_id: to_string(attrs[:guild_id]),
          title: attrs[:title],
          subject_discord_id: attrs[:subject_discord_id] && to_string(attrs[:subject_discord_id]),
          created_by: "system",
          state: "open",
          locks_at: locks_at,
          auto: true,
          riot_game_id: to_string(attrs[:riot_game_id]),
          riot_platform_id: attrs[:riot_platform_id],
          riot_match_id: attrs[:riot_match_id],
          subject_puuid: attrs[:subject_puuid],
          riot_regional_route: attrs[:riot_regional_route],
          game_started_at: attrs[:game_started_at],
          riot_participants: attrs[:riot_participants],
          next_riot_poll_at:
            DateTime.utc_now()
            |> DateTime.truncate(:second)
            |> DateTime.add(Ddbm.Riot.Config.tracking_poll_seconds(), :second),
          auto_status: "watching",
          type: "league",
          house_match_per_person: Config.house_match_per_person(),
          max_payout_multiple: Config.max_payout_multiple()
        },
        streak_attrs(attrs[:guild_id], subject_ids)
      )

    changeset =
      Match.create_changeset(%Match{}, match_attrs)

    Ecto.Multi.new()
    |> Ecto.Multi.insert(:match, changeset)
    |> Ecto.Multi.run(:subjects, fn repo, %{match: match} ->
      insert_match_subjects(repo, match, attrs[:subjects] || [])
    end)
    |> Repo.transaction()
    |> case do
      {:ok, %{match: match}} ->
        notify(match.id, match.guild_id)
        {:ok, Repo.preload(match, [:bets, :subjects])}

      {:error, :match, %Ecto.Changeset{} = changeset, _changes} ->
        if riot_game_conflict?(changeset) do
          {:error, :duplicate_game}
        else
          {:error, changeset}
        end

      {:error, :subjects, reason, _changes} ->
        {:error, reason}
    end
  end

  def open_auto_match(_attrs), do: {:error, :missing_authoritative_lock}

  defp streak_attrs(guild_id, [single_id]) do
    case subject_streak(guild_id, single_id) do
      {outcome, count} ->
        bps = streak_multiplier_bps(count)

        if bps > 1000 do
          %{streak_outcome: outcome, streak_count: count, streak_multiplier_bps: bps}
        else
          %{}
        end

      nil ->
        %{}
    end
  end

  defp streak_attrs(_guild_id, _ids), do: %{}

  defp riot_game_conflict?(%Ecto.Changeset{errors: errors}) do
    Enum.any?(errors, fn {field, {_msg, opts}} ->
      field == :riot_game_id and opts[:constraint] == :unique
    end)
  end

  @doc """
  Returns the subset of `riot_game_ids` that already have a match (any state).
  Used by the worker to skip games it has already opened, resolved, or that
  were manually handled.
  """
  def existing_riot_game_ids(riot_game_ids) when is_list(riot_game_ids) do
    Match
    |> where([m], m.riot_game_id in ^riot_game_ids)
    |> select([m], m.riot_game_id)
    |> Repo.all()
    |> MapSet.new()
  end

  @doc "Lists auto matches that are still open or locked (bets preloaded)."
  def list_auto_pending_matches do
    Match
    |> where([m], m.auto == true and m.state in ["open", "locked"])
    |> order_by([m], asc: m.inserted_at)
    |> Repo.all()
    |> Repo.preload([:bets, :subjects])
  end

  @doc "Lists due Riot tracking/result work in priority order."
  def list_due_riot_matches(status, now \\ DateTime.utc_now()) do
    Match
    |> where([m], m.auto_status == ^status and m.state in ["open", "locked"])
    |> where([m], is_nil(m.next_riot_poll_at) or m.next_riot_poll_at <= ^now)
    |> order_by([m], asc_nulls_first: m.next_riot_poll_at, asc: m.id)
    |> Repo.all()
    |> Repo.preload([:bets, :subjects])
  end

  @doc "Records a Riot poll and schedules the next attempt without sleeping."
  def schedule_riot_poll(%Match{} = match, seconds) do
    now = DateTime.utc_now() |> DateTime.truncate(:second)

    Match
    |> where([m], m.id == ^match.id and m.state in ["open", "locked"])
    |> where([m], m.auto_status == ^match.auto_status)
    |> Repo.update_all(
      set: [
        last_riot_poll_at: now,
        next_riot_poll_at: DateTime.add(now, seconds, :second),
        updated_at: now
      ]
    )
    |> case do
      {1, _} -> {:ok, Repo.get!(Match, match.id)}
      {0, _} -> {:error, :stale_poll}
    end
  end

  @doc "Records a successful spectator check and clears consecutive misses."
  def record_riot_tracking_success(%Match{} = match) do
    update_tracking_counter(match.id, fn current, now ->
      current
      |> Match.auto_status_changeset(%{
        riot_tracking_misses: 0,
        last_riot_poll_at: now,
        next_riot_poll_at: DateTime.add(now, Ddbm.Riot.Config.tracking_poll_seconds(), :second)
      })
      |> Repo.update()
    end)
  end

  @doc "Records one conclusive spectator miss and schedules confirmation."
  def record_riot_tracking_miss(%Match{} = match) do
    update_tracking_counter(match.id, fn current, now ->
      current
      |> Match.auto_status_changeset(%{
        riot_tracking_misses: current.riot_tracking_misses + 1,
        last_riot_poll_at: now,
        next_riot_poll_at: DateTime.add(now, Ddbm.Riot.Config.tracking_poll_seconds(), :second)
      })
      |> Repo.update()
    end)
  end

  defp update_tracking_counter(match_id, fun) do
    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match_id)

      if current.state not in ["open", "locked"] or current.auto_status != "watching" do
        Repo.rollback(:not_watching)
      end

      now = DateTime.utc_now() |> DateTime.truncate(:second)

      case fun.(current, now) do
        {:ok, updated} -> updated
        {:error, reason} -> Repo.rollback(reason)
      end
    end)
  end

  @doc "Lists every auto-resolvable match awaiting a Riot result."
  def list_result_pending_matches do
    Match
    |> where([m], m.auto_status == "awaiting_result")
    |> where([m], m.state in ["open", "locked"])
    |> order_by([m], asc: m.inserted_at)
    |> Repo.all()
    |> Repo.preload([:bets, :subjects])
  end

  @doc "Lists manually opened tracked matches still searching for their Riot result."
  def list_searching_matches do
    Match
    |> where([m], m.auto == false and m.auto_status == "searching")
    |> where([m], m.state in ["open", "locked"])
    |> order_by([m], asc: m.inserted_at)
    |> Repo.all()
    |> Repo.preload([:bets, :subjects])
  end

  @doc """
  Attaches a finished Riot game to a manually tracked match and transitions it
  from `searching` to `awaiting_result`. The update is guarded by current match
  state and the unique Riot-game index.
  """
  def attach_riot_match(%Match{} = match, attrs) do
    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match.id)

      if current.state not in ["open", "locked"] or current.auto_status != "searching" do
        Repo.rollback(:not_searching)
      end

      changes = %{
        riot_game_id: to_string(attrs[:riot_game_id]),
        riot_platform_id: attrs[:riot_platform_id],
        riot_match_id: attrs[:riot_match_id],
        subject_puuid: attrs[:subject_puuid],
        riot_regional_route: attrs[:riot_regional_route],
        game_started_at: attrs[:game_started_at],
        game_ended_at: attrs[:game_ended_at],
        next_riot_poll_at:
          DateTime.utc_now() |> DateTime.add(120, :second) |> DateTime.truncate(:second),
        auto_status: "awaiting_result"
      }

      case current |> Match.riot_correlation_changeset(changes) |> Repo.update() do
        {:ok, updated} ->
          updated

        {:error, changeset} ->
          if riot_game_conflict?(changeset),
            do: Repo.rollback(:duplicate_game),
            else: Repo.rollback(changeset)
      end
    end)
    |> case do
      {:ok, updated} ->
        notify(updated.id, updated.guild_id)
        {:ok, updated}

      {:error, reason} ->
        {:error, reason}
    end
  end

  @doc """
  Marks an auto match's game as ended (it disappeared from the live feed):
  `auto_status` becomes `"awaiting_result"` and `game_ended_at` is stored so
  the result-poll timeout can be measured.
  """
  def mark_game_ended(%Match{} = match, %DateTime{} = ended_at) do
    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match.id)

      if current.state not in ["open", "locked"] or current.auto_status != "watching" do
        Repo.rollback(:not_watching)
      end

      current
      |> Match.auto_status_changeset(%{
        auto_status: "awaiting_result",
        game_ended_at: DateTime.truncate(ended_at, :second)
      })
      |> Repo.update!()
    end)
    |> tap_ok(fn m -> notify(m.id, m.guild_id) end)
  end

  @doc """
  Marks an auto match abandoned (no result arrived within the timeout) and
  broadcasts a `{:betting_notice, guild_id, text}` asking for manual
  resolution. The match stays open/locked so an admin can still resolve or
  cancel it.
  """
  def mark_abandoned(%Match{} = match) do
    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match.id)

      if current.state not in ["open", "locked"] or current.auto_status != "awaiting_result" do
        Repo.rollback(:not_awaiting_result)
      end

      current
      |> Match.auto_status_changeset(%{auto_status: "abandoned"})
      |> Repo.update!()
    end)
    |> tap_ok(fn m ->
      notify(m.id, m.guild_id)

      broadcast_notice(
        m.guild_id,
        "⚠️ No result arrived for match ##{m.id} (**#{m.title}**). " <>
          "Please resolve or cancel it manually with `/bet resolve` or `/bet cancel`."
      )
    end)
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
  re-checks state, caps, the subject rule, one-side-per-user, and escrows the
  stake with a balance check. A user can add to an existing bet on the same
  side, but cannot bet the other side.

  Returns `{:ok, bet}` or `{:error, reason}` where reason is one of
  `:locked`, `:invalid_side`, `:invalid_amount`, `:subject_must_bet_win`,
  `:other_side`, `:already_bet`, `:insufficient_balance`.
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
      |> Ecto.Multi.run(:bet, fn repo, %{match: m} ->
        case repo.get_by(Bet, match_id: m.id, user_id: user_id) do
          nil ->
            %Bet{}
            |> Bet.create_changeset(%{
              match_id: m.id,
              user_id: user_id,
              side: side,
              amount: amount,
              status: "active"
            })
            |> repo.insert()
            |> case do
              {:ok, bet} -> {:ok, %{bet: bet, old_amount: nil}}
              error -> error
            end

          %Bet{side: ^side, amount: old_amount} = bet ->
            bet
            |> Bet.amount_changeset(%{amount: old_amount + amount})
            |> repo.update()
            |> case do
              {:ok, bet} -> {:ok, %{bet: bet, old_amount: old_amount}}
              error -> error
            end

          %Bet{} ->
            {:error, :other_side}
        end
      end)
      |> Ecto.Multi.run(:stake, fn repo, %{bet: %{bet: bet, old_amount: old_amount}} ->
        ref = if old_amount, do: "#{bet.id}:#{old_amount}", else: to_string(bet.id)
        Economy.debit_within(repo, user_id, amount, "bet_stake", ref)
      end)
      |> Repo.transaction()
      |> normalize_place_bet_result()
      |> tap_ok(fn bet -> notify(bet.match_id, match.guild_id) end)
    end
  end

  defp validate_side(side) when side in ["win", "lose"], do: :ok
  defp validate_side(_), do: {:error, :invalid_side}

  defp validate_amount(amount) when is_integer(amount) and amount > 0, do: :ok

  defp validate_amount(_), do: {:error, :invalid_amount}

  defp reload_open_match(repo, match_id) do
    case lock_match_row(repo, match_id) do
      nil ->
        {:error, :not_found}

      %Match{state: "open"} = m ->
        m = repo.preload(m, :subjects)
        if locked?(m), do: {:error, :locked}, else: {:ok, m}

      %Match{} ->
        {:error, :locked}
    end
  end

  defp check_subject_side(%Match{} = match, user_id, side) do
    cond do
      user_id not in subject_discord_ids(match) -> {:ok, :ok}
      side == "win" -> {:ok, :ok}
      true -> {:error, :subject_must_bet_win}
    end
  end

  defp insert_match_subjects(_repo, _match, []), do: {:ok, []}

  defp insert_match_subjects(repo, match, subjects) do
    Enum.reduce_while(subjects, {:ok, []}, fn attrs, {:ok, inserted} ->
      attrs = Map.put(attrs, :match_id, match.id)

      case repo.insert(MatchSubject.create_changeset(struct(MatchSubject), attrs)) do
        {:ok, subject} -> {:cont, {:ok, [subject | inserted]}}
        {:error, reason} -> {:halt, {:error, reason}}
      end
    end)
  end

  defp normalize_place_bet_result({:ok, %{bet: %{bet: bet}}}), do: {:ok, bet}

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
    actor = to_string(actor)

    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match.id)

      cond do
        not can_manage?(current, actor) -> Repo.rollback(:unauthorized)
        current.state != "open" -> Repo.rollback(:not_open)
        true -> current |> Match.state_changeset(%{state: "locked"}) |> Repo.update!()
      end
    end)
    |> tap_ok(fn m -> notify(m.id, m.guild_id) end)
  end

  @doc """
  Locks every match whose `locks_at` has passed while still `open` (the
  timestamp-based auto-lock, run from a periodic job). Returns the list of
  matches that were locked and broadcasts each so its embed flips to yellow.
  """
  def auto_lock_due_matches(now \\ DateTime.utc_now()) do
    due_ids =
      Match
      |> where([m], m.state == "open" and m.locks_at <= ^now)
      |> select([m], m.id)
      |> Repo.all()

    Enum.flat_map(due_ids, fn match_id ->
      {count, _} =
        Match
        |> where([m], m.id == ^match_id and m.state == "open" and m.locks_at <= ^now)
        |> Repo.update_all(set: [state: "locked", updated_at: DateTime.utc_now()])

      case count do
        1 ->
          locked = Repo.get!(Match, match_id)
          notify(locked.id, locked.guild_id)
          [locked]

        0 ->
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

    if outcome not in ["win", "lose"] do
      {:error, :invalid_outcome}
    else
      Repo.transaction(fn ->
        current = lock_match_row!(Repo, match.id)

        cond do
          not can_manage?(current, actor) ->
            Repo.rollback(:unauthorized)

          current.state not in ["open", "locked"] or pending_confirmation?(current) ->
            Repo.rollback(:not_resolvable)

          resolver_has_stake?(Repo, current.id, actor) ->
            updated =
              current
              |> Match.state_changeset(%{
                state: "locked",
                outcome: outcome,
                resolved_by: actor,
                confirmed_by: nil
              })
              |> Repo.update!()

            {:pending_confirmation, updated}

          true ->
            {:resolved, settle_within(Repo, current, outcome, actor, nil)}
        end
      end)
      |> normalize_resolution_result()
    end
  end

  @doc """
  Confirms a pending resolution and pays out. The confirmer must be a *different*
  bettor than the resolver, or an admin (and not the resolver). Returns
  `{:ok, :resolved, match}` or `{:error, reason}`.
  """
  def confirm_resolution(%Match{} = match, confirmer) do
    confirmer = to_string(confirmer)

    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match.id)

      cond do
        not pending_confirmation?(current) ->
          Repo.rollback(:not_pending)

        confirmer == to_string(current.resolved_by) ->
          Repo.rollback(:cannot_self_confirm)

        not (Admin.admin?(confirmer) or resolver_has_stake?(Repo, current.id, confirmer)) ->
          Repo.rollback(:unauthorized)

        true ->
          {:resolved,
           settle_within(Repo, current, current.outcome, current.resolved_by, confirmer)}
      end
    end)
    |> normalize_resolution_result()
  end

  @doc """
  Resolves a match as an admin and pays out immediately, including a match
  awaiting confirmation. Admin authority substitutes for the second party.

  Returns `{:ok, :resolved, match}` or `{:error, reason}`.
  """
  def admin_resolve_match(%Match{} = match, outcome, actor) do
    actor = to_string(actor)

    cond do
      outcome not in ["win", "lose"] -> {:error, :invalid_outcome}
      not Admin.admin?(actor) -> {:error, :unauthorized}
      true -> settle_transaction(match.id, outcome, actor, actor)
    end
  end

  @doc """
  Resolves a match with `outcome` on behalf of the system (Riot auto-betting).
  Bypasses actor checks and the pending-confirmation branch: the Riot result is
  authoritative. The in-transaction state re-guard in the payout keeps this
  race-safe against a concurrent manual resolve.

  Returns `{:ok, :resolved, match}` or `{:error, reason}`.
  """
  def system_resolve_match(%Match{} = match, outcome) do
    if outcome in ["win", "lose"],
      do: settle_transaction(match.id, outcome, "system", nil),
      else: {:error, :invalid_outcome}
  end

  defp resolver_has_stake?(repo, match_id, user_id) do
    Bet
    |> where([b], b.match_id == ^match_id and b.user_id == ^to_string(user_id))
    |> repo.exists?()
  end

  defp settle_transaction(match_id, outcome, resolved_by, confirmed_by) do
    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match_id)

      if current.state not in ["open", "locked"] do
        Repo.rollback(:not_resolvable)
      end

      {:resolved, settle_within(Repo, current, outcome, resolved_by, confirmed_by)}
    end)
    |> normalize_resolution_result()
  end

  defp normalize_resolution_result({:ok, {status, updated}})
       when status in [:pending_confirmation, :resolved] do
    notify(updated.id, updated.guild_id)
    {:ok, status, updated}
  end

  defp normalize_resolution_result({:error, reason}), do: {:error, reason}

  # The match row is locked before this function is entered. Bet placement
  # takes the same lock, so the stake set cannot change while settlement is
  # calculated and written.
  defp settle_within(repo, %Match{} = match, outcome, resolved_by, confirmed_by) do
    bets =
      Bet
      |> where([b], b.match_id == ^match.id)
      |> repo.all()

    pool_balance = Economy.pool_balance(match.guild_id, repo)

    %{winners: winners, losers: losers, pool_delta: pool_delta} =
      payouts =
      compute_payouts(
        bets,
        outcome,
        pool_balance,
        streak_opts(match),
        payout_config(match)
      )

    updated =
      match
      |> Match.state_changeset(%{
        state: "resolved",
        outcome: outcome,
        resolved_by: to_string(resolved_by),
        confirmed_by: confirmed_by && to_string(confirmed_by)
      })
      |> repo.update!()

    Enum.each(winners, fn %{bet: bet, winnings: winnings, total: total} ->
      case Economy.credit(bet.user_id, total, "bet_payout", to_string(bet.id)) do
        {:ok, _entry} -> :ok
        {:error, reason} -> repo.rollback({:payout_failed, reason})
      end

      bet
      |> Bet.status_changeset(%{status: "won", payout: winnings})
      |> repo.update!()
    end)

    Enum.each(losers, fn bet ->
      bet |> Bet.status_changeset(%{status: "lost", payout: 0}) |> repo.update!()
    end)

    apply_pool_delta(match, pool_delta)

    %Settlement{}
    |> Settlement.changeset(%{
      match_id: match.id,
      outcome: outcome,
      winning_stakes: payouts.winning_stakes,
      losing_stakes: payouts.losing_stakes,
      pool_balance_before: pool_balance,
      pool_delta: payouts.pool_delta,
      pool_draw: payouts.pool_draw,
      minted: payouts.minted,
      settled_at: DateTime.utc_now() |> DateTime.truncate(:second)
    })
    |> repo.insert!()

    updated
  end

  defp lock_match_row(repo, match_id) do
    query = where(Match, [m], m.id == ^match_id)

    if repo.__adapter__() == Ecto.Adapters.SQLite3 do
      # SQLite has no row-level `FOR UPDATE`; claim its transaction-wide write
      # lock before reading instead. The no-op update is rolled back with the
      # surrounding transaction and serializes all match state/money changes.
      Ecto.Adapters.SQL.query!(repo, "UPDATE matches SET state = state WHERE id = ?", [match_id])
      repo.one(query)
    else
      query |> lock("FOR UPDATE") |> repo.one()
    end
  end

  defp lock_match_row!(repo, match_id) do
    case lock_match_row(repo, match_id) do
      nil -> repo.rollback(:not_found)
      match -> match
    end
  end

  # Moves the computed pool delta for a match (inside the payout transaction).
  # Positive -> deposit surplus losing stakes; negative -> withdraw the pool
  # draw that funded winner payouts. Idempotent via ref "match:<id>".
  defp apply_pool_delta(_match, 0), do: :ok

  defp apply_pool_delta(%Match{} = match, delta) do
    pool_user = Economy.pool_user_id(match.guild_id)
    ref = "match:#{match.id}"

    result =
      if delta > 0 do
        Economy.credit(pool_user, delta, "pool_deposit", ref)
      else
        Economy.debit_within(Repo, pool_user, -delta, "pool_withdrawal", ref)
      end

    case result do
      {:ok, _entry} -> :ok
      {:error, reason} -> Repo.rollback({:pool_failed, reason})
    end
  end

  @doc """
  Pure payout computation. Given a list of bets (each with `:side`, `:amount`,
  `:user_id`, and `:id`), the winning `outcome`, and the guild's overflow
  `pool_balance` (default 0),
  returns `%{winners: [%{bet:, winnings:, total:}], losers: [bet],
  winning_stakes:, losing_stakes:, pool_delta:, pool_draw:, minted:}`.

  - `winning_stakes` = sum of stakes on the winning side.
  - `losing_stakes` = sum of stakes on the losing side.
  - Each winner's pro-rata share of losing stakes is capped at
    `max_payout_multiple * stake`, without redistributing clipped shares.
  - The house raises winnings to at least
    `min(stake, house_match_per_person)` when the capped share is smaller;
    `total = stake + winnings`.
  - House top-ups are funded pool-first. `pool_draw` is the amount withdrawn
    and `minted` is the remaining top-up after the pool is exhausted.
  - `pool_delta` is the signed net pool movement: unused losing stakes flow in,
    and the pool-funded portion of house top-ups flows out.
  - No winners: all losing stakes flow into the pool (`pool_delta =
    losing_stakes`) instead of being burned.
  """
  def compute_payouts(bets, outcome, pool_balance \\ 0, streak \\ nil) do
    compute_payouts(bets, outcome, pool_balance, streak, %{
      house_match_per_person: Config.house_match_per_person(),
      max_payout_multiple: Config.max_payout_multiple()
    })
  end

  @doc false
  def compute_payouts(bets, outcome, pool_balance, streak, payout_config) do
    house_match_per_person = payout_config.house_match_per_person
    max_payout_multiple = payout_config.max_payout_multiple
    {winners, losers} = Enum.split_with(bets, &(&1.side == outcome))
    winning_stakes = winners |> Enum.map(& &1.amount) |> Enum.sum()
    losing_stakes = losers |> Enum.map(& &1.amount) |> Enum.sum()

    if winning_stakes == 0 do
      %{
        winners: [],
        losers: losers,
        winning_stakes: 0,
        losing_stakes: losing_stakes,
        pool_delta: losing_stakes,
        pool_draw: 0,
        minted: 0
      }
    else
      winner_payouts =
        Enum.map(winners, fn bet ->
          raw_share = div(bet.amount * losing_stakes, winning_stakes)
          capped_share = min(raw_share, max_payout_multiple * bet.amount)
          house_floor = min(bet.amount, house_match_per_person)
          base = max(capped_share, house_floor)
          bonus = streak_bonus(base, outcome, streak)
          winnings = base + bonus

          %{
            bet: bet,
            winnings: winnings,
            total: bet.amount + winnings,
            capped_share: capped_share
          }
        end)

      capped_paid = winner_payouts |> Enum.map(& &1.capped_share) |> Enum.sum()

      house_topup =
        winner_payouts
        |> Enum.map(&max(&1.winnings - &1.capped_share, 0))
        |> Enum.sum()

      pot_surplus = losing_stakes - capped_paid
      pool_draw = min(pool_balance, house_topup)
      minted = house_topup - pool_draw
      pool_delta = pot_surplus - pool_draw

      %{
        winners: Enum.map(winner_payouts, &Map.delete(&1, :capped_share)),
        losers: losers,
        winning_stakes: winning_stakes,
        losing_stakes: losing_stakes,
        pool_delta: pool_delta,
        pool_draw: pool_draw,
        minted: minted
      }
    end
  end

  defp streak_bonus(base, outcome, {bonus_side, bps})
       when bonus_side == outcome and bps > 1000,
       do: div(base * (bps - 1000), 1000)

  defp streak_bonus(_, _, _), do: 0

  defp streak_opts(%Match{streak_outcome: o, streak_multiplier_bps: bps})
       when o in ["win", "lose"] and is_integer(bps) and bps > 1000,
       do: {opposite_side(o), bps}

  defp streak_opts(%Match{}), do: nil
  defp opposite_side("win"), do: "lose"
  defp opposite_side("lose"), do: "win"

  defp payout_config(%Match{} = match) do
    %{
      house_match_per_person: match.house_match_per_person || Config.house_match_per_person(),
      max_payout_multiple: match.max_payout_multiple || Config.max_payout_multiple()
    }
  end

  @doc """
  Estimates the selected bet's return if its side wins using the current match
  bets and house pool. The value can change as later bets are placed.
  """
  def potential_payout(%Match{} = match, %Bet{} = bet) do
    match = Repo.preload(match, :bets)

    payouts =
      compute_payouts(
        match.bets,
        bet.side,
        Economy.pool_balance(match.guild_id),
        streak_opts(match),
        payout_config(match)
      )

    case Enum.find(payouts.winners, &(&1.bet.id == bet.id)) do
      nil -> %{stake: bet.amount, winnings: 0, total: bet.amount}
      winner -> %{stake: bet.amount, winnings: winner.winnings, total: winner.total}
    end
  end

  @doc "Estimates the profit for a user's hypothetical additional stake."
  def estimate_payout(%Match{} = match, user_id, side, amount) when is_integer(amount) do
    if amount <= 0 do
      %{winnings: 0}
    else
      user_id = to_string(user_id)
      bets = list_bets(match.id)

      hypothetical_bets =
        case Enum.find(bets, &(&1.user_id == user_id and &1.side == side)) do
          nil ->
            [%Bet{id: :virtual, user_id: user_id, side: side, amount: amount} | bets]

          existing ->
            Enum.map(bets, fn bet ->
              if bet.id == existing.id, do: %{bet | amount: bet.amount + amount}, else: bet
            end)
        end

      payouts =
        compute_payouts(
          hypothetical_bets,
          side,
          Economy.pool_balance(match.guild_id),
          streak_opts(match),
          payout_config(match)
        )

      case Enum.find(payouts.winners, &(&1.bet.user_id == user_id)) do
        nil -> %{winnings: 0}
        winner -> %{winnings: winner.winnings}
      end
    end
  end

  def estimate_payout(%Match{}, _user_id, _side, _amount), do: %{winnings: 0}

  ## Cancel

  @doc """
  Cancels a pre-resolved match (creator or admin) and refunds every active bet
  (`bet_refund` ledger entry, status `refunded`). Returns `{:ok, match}` or
  `{:error, reason}`.
  """
  def cancel_match(%Match{} = match, actor) do
    do_cancel(match.id, to_string(actor))
  end

  @doc """
  Cancels a match on behalf of the system (Riot auto-betting, e.g. a remake)
  and refunds every active bet. Same transaction body as `cancel_match/2`,
  skipping only the actor check. Pools are never touched on cancel.
  """
  def system_cancel_match(%Match{} = match) do
    do_cancel(match.id, nil)
  end

  # Cancels + refunds in one transaction, re-guarding state. Idempotent by
  # state guard + the ledger unique index (ref = bet id).
  defp do_cancel(match_id, actor) do
    Repo.transaction(fn ->
      current = lock_match_row!(Repo, match_id)

      cond do
        not is_nil(actor) and not can_manage?(current, actor) ->
          Repo.rollback(:unauthorized)

        current.state not in ["open", "locked"] ->
          Repo.rollback(:not_cancelable)

        true ->
          :ok
      end

      bets =
        Bet
        |> where([b], b.match_id == ^current.id)
        |> Repo.all()

      Enum.each(bets, fn bet ->
        if bet.status == "active" do
          case Economy.credit(bet.user_id, bet.amount, "bet_refund", to_string(bet.id)) do
            {:ok, _} -> :ok
            {:error, reason} -> Repo.rollback({:refund_failed, reason})
          end

          {:ok, _} = bet |> Bet.status_changeset(%{status: "refunded"}) |> Repo.update()
        end
      end)

      current |> Match.state_changeset(%{state: "canceled"}) |> Repo.update!()
    end)
    |> tap_ok(fn m -> notify(m.id, m.guild_id) end)
  end

  ## Discord message bookkeeping

  @doc "Stores the Discord message/thread ids for a match's live embed."
  def set_discord_message(%Match{} = match, attrs) do
    match |> Match.discord_changeset(attrs) |> Repo.update()
  end
end
