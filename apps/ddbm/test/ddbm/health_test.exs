defmodule Ddbm.HealthTest do
  use ExUnit.Case, async: false

  alias Ddbm.Health

  setup do
    if :ets.whereis(:ddbm_health) != :undefined do
      :ets.delete_all_objects(:ddbm_health)
    end

    :ok
  end

  test "report transitions from ok to degraded to down over the grace window" do
    assert Health.report().status == :ok

    now = System.system_time(:second)
    Health.put(:last_verdict, :wedged)
    Health.put(:down_since, now)
    assert Health.report().status == :degraded

    Health.put(:down_since, now - 2)
    assert Health.report().status == :down
  end

  test "mark_gateway_event is a no-op without its table" do
    assert :ok = Supervisor.terminate_child(Ddbm.Supervisor, Ddbm.Health)
    assert :ok = Health.mark_gateway_event()
    assert :ok = Health.put(:k, 1)
    assert Health.get(:k, :default) == :default
    assert {:ok, _pid} = Supervisor.restart_child(Ddbm.Supervisor, Ddbm.Health)
  end
end
