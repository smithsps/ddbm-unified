defmodule Ddbm.BettingNotifications do
  @moduledoc """
  Persistence for the Discord betting-notification role and result deliveries.

  This is deliberately separate from `Ddbm.Betting`: notification delivery is
  retryable infrastructure and must not become part of the wager transaction.
  """

  import Ecto.Query

  alias Ddbm.Betting.{Match, NotificationSubscription}
  alias Ddbm.{Repo, Tokens}

  @doc "Enables today's betting alerts, extending an existing subscription idempotently."
  def enable_today(guild_id, user_id, now \\ DateTime.utc_now()) do
    now = DateTime.truncate(now, :second)
    expires_at = next_economy_boundary(now)

    %NotificationSubscription{}
    |> NotificationSubscription.changeset(%{
      guild_id: to_string(guild_id),
      user_id: to_string(user_id),
      expires_at: expires_at
    })
    |> Repo.insert(
      on_conflict: [set: [expires_at: expires_at, updated_at: now]],
      conflict_target: [:guild_id, :user_id],
      returning: true
    )
  end

  @doc "Disables alerts and returns whether a subscription existed."
  def mute(guild_id, user_id) do
    {count, _} =
      NotificationSubscription
      |> where(
        [s],
        s.guild_id == ^to_string(guild_id) and s.user_id == ^to_string(user_id)
      )
      |> Repo.delete_all()

    {:ok, count > 0}
  end

  @doc "Returns non-expired subscriptions for a guild."
  def list_active(guild_id, now \\ DateTime.utc_now()) do
    NotificationSubscription
    |> where([s], s.guild_id == ^to_string(guild_id) and s.expires_at > ^now)
    |> order_by([s], asc: s.user_id)
    |> Repo.all()
  end

  def active?(guild_id, now \\ DateTime.utc_now()) do
    NotificationSubscription
    |> where([s], s.guild_id == ^to_string(guild_id) and s.expires_at > ^now)
    |> Repo.exists?()
  end

  @doc "Returns whether a guild member has a non-expired daily subscription."
  def subscribed?(guild_id, user_id, now \\ DateTime.utc_now()) do
    NotificationSubscription
    |> where(
      [s],
      s.guild_id == ^to_string(guild_id) and s.user_id == ^to_string(user_id) and
        s.expires_at > ^now
    )
    |> Repo.exists?()
  end

  @doc "Returns expired subscriptions; callers delete each only after role removal succeeds."
  def list_expired(guild_id, now \\ DateTime.utc_now()) do
    NotificationSubscription
    |> where([s], s.guild_id == ^to_string(guild_id) and s.expires_at <= ^now)
    |> order_by([s], asc: s.user_id)
    |> Repo.all()
  end

  def delete(%NotificationSubscription{} = subscription), do: Repo.delete(subscription)

  @doc "Resolved matches with bets whose result announcement is still unsent."
  def list_pending_result_matches(guild_id) do
    Match
    |> join(:inner, [m], b in assoc(m, :bets))
    |> where(
      [m, _b],
      m.guild_id == ^to_string(guild_id) and m.state == "resolved" and
        is_nil(m.discord_result_message_id)
    )
    |> distinct(true)
    |> order_by([m], asc: m.id)
    |> preload([:bets, :subjects])
    |> Repo.all()
  end

  @doc "The next shared economy-day boundary."
  def next_economy_boundary(%DateTime{} = now) do
    now
    |> Tokens.beginning_of_day()
    |> DateTime.add(24 * 60 * 60, :second)
  end
end
