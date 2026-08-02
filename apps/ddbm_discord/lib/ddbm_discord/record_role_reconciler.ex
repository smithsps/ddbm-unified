defmodule DdbmDiscord.RecordRoleReconciler do
  @moduledoc """
  Recalculates authoritative betting records and reconciles their pre-created
  Discord roles. Discord failures are logged and retried; they never feed back
  into match settlement.
  """

  use GenServer
  require Logger

  alias Ddbm.Betting
  alias Ddbm.Betting.Records
  alias DdbmDiscord.DiscordApi

  @interval :timer.minutes(1)
  @roles %{
    "oracle" => {"betting-oracle", "Betting Oracle"},
    "hot_hand" => {"betting-hot-hand", "Betting Hot Hand"},
    "high_roller" => {"betting-high-roller", "Betting High Roller"}
  }

  def start_link(opts) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    Betting.subscribe()
    send(self(), :startup_reconcile)
    {:ok, %{initialized?: false}}
  end

  @impl true
  def handle_info(:startup_reconcile, state) do
    reconcile(false)
    schedule()
    {:noreply, %{state | initialized?: true}}
  end

  def handle_info(:reconcile, state) do
    reconcile(state.initialized?)
    schedule()
    {:noreply, state}
  end

  def handle_info({:match_changed, match_id, guild_id}, state) do
    if configured_guild?(guild_id) and Records.eligible_match_id?(match_id) do
      reconcile(state.initialized?)
    end

    {:noreply, state}
  end

  def handle_info(_message, state), do: {:noreply, state}

  defp reconcile(announce?) do
    with guild_id when not is_nil(guild_id) <- configured_guild_id() do
      Records.recalculate(guild_id)

      discord_guild_id = snowflake!(guild_id)

      case DiscordApi.guild_roles(discord_guild_id) do
        {:ok, roles} -> reconcile_holders(guild_id, discord_guild_id, roles, announce?)
        {:error, reason} -> log_failure("load guild roles", reason)
      end
    end
  rescue
    error ->
      Logger.error("RecordRoleReconciler: reconciliation failed: #{Exception.message(error)}")
  end

  defp reconcile_holders(guild_id, discord_guild_id, roles, announce?) do
    role_ids = Map.new(roles, &{&1.name, &1.id})

    changes =
      guild_id
      |> Records.list_role_states()
      |> Enum.filter(&role_change_pending?/1)
      |> Enum.reduce([], fn holder, changes ->
        {role_name, label} = Map.fetch!(@roles, holder.record)

        case Map.fetch(role_ids, role_name) do
          :error ->
            log_failure("find role #{role_name}", :role_not_found)
            changes

          {:ok, role_id} ->
            case transfer_role(discord_guild_id, role_id, holder) do
              :ok ->
                assigned_user_id = if holder.active, do: holder.user_id, else: nil
                {:ok, _holder} = Records.mark_role_reconciled(holder, assigned_user_id)
                if holder.active, do: [{label, holder} | changes], else: changes

              {:error, reason} ->
                log_failure("transfer role #{role_name}", reason)
                changes
            end
        end
      end)

    if announce? and changes != [], do: announce_changes(Enum.reverse(changes))
  end

  defp transfer_role(guild_id, role_id, holder) do
    with :ok <- maybe_remove(guild_id, holder.discord_role_user_id, role_id),
         :ok <- maybe_add(guild_id, holder, role_id) do
      :ok
    end
  end

  defp role_change_pending?(%{active: false, discord_role_user_id: nil}), do: false
  defp role_change_pending?(%{active: false}), do: true
  defp role_change_pending?(holder), do: holder.discord_role_user_id != holder.user_id

  defp maybe_add(guild_id, %{active: true, user_id: user_id}, role_id),
    do: normalize(DiscordApi.add_member_role(guild_id, user_id, role_id))

  defp maybe_add(_guild_id, %{active: false}, _role_id), do: :ok

  defp maybe_remove(_guild_id, nil, _role_id), do: :ok

  defp maybe_remove(guild_id, user_id, role_id),
    do: normalize(DiscordApi.remove_member_role(guild_id, user_id, role_id))

  defp announce_changes(changes) do
    case betting_channel_id() do
      nil ->
        :ok

      channel_id ->
        lines =
          Enum.map(changes, fn {label, holder} ->
            "🏆 **#{label}:** <@#{holder.user_id}> — #{metric_text(holder)}"
          end)

        case DiscordApi.create_message(channel_id,
               content: "Betting records updated!\n" <> Enum.join(lines, "\n")
             ) do
          {:ok, _message} -> :ok
          {:error, reason} -> log_failure("announce record changes", reason)
        end
    end
  end

  defp metric_text(%{record: "oracle", details: details}) do
    "#{details["recent_wins"]}/#{details["recent_picks"]} across the latest picks"
  end

  defp metric_text(%{record: "hot_hand", metric: metric}), do: "#{metric}-pick win streak"
  defp metric_text(%{record: "high_roller", metric: metric}), do: "+#{metric} coins net"

  defp normalize({:ok}), do: :ok
  defp normalize({:ok, _value}), do: :ok
  defp normalize({:error, reason}), do: {:error, reason}

  defp configured_guild?(guild_id), do: to_string(guild_id) == configured_guild_id()

  defp configured_guild_id do
    case Application.get_env(:ddbm_discord, :guild_id) do
      nil -> nil
      guild_id -> to_string(guild_id)
    end
  end

  defp snowflake!(guild_id) when is_integer(guild_id), do: guild_id

  defp snowflake!(guild_id) do
    case Integer.parse(to_string(guild_id)) do
      {value, ""} -> value
      _ -> raise ArgumentError, "Discord guild id is not a snowflake"
    end
  end

  defp betting_channel_id do
    Application.get_env(:ddbm_discord, :betting_channel_id) ||
      Application.get_env(:ddbm_discord, :bot_channel_id)
  end

  defp schedule, do: Process.send_after(self(), :reconcile, @interval)

  defp log_failure(action, reason) do
    Logger.error("RecordRoleReconciler: failed to #{action}: #{inspect(reason)}; will retry")
  end
end
