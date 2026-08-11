defmodule Ddbm.Workers.GatewayHealthCheckWorkerTest do
  use ExUnit.Case, async: true

  alias Ddbm.Workers.GatewayHealthCheckWorker, as: Worker

  describe "action_for/2" do
    test "does nothing while the unhealthy streak is below the threshold" do
      assert Worker.action_for(1, true) == :noop
      assert Worker.action_for(2, true) == :noop
    end

    test "does nothing at/above the threshold if the reconnect cooldown hasn't elapsed" do
      assert Worker.action_for(3, false) == :noop
      assert Worker.action_for(10, false) == :noop
    end

    test "reconnects once the streak reaches the threshold and the cooldown has elapsed" do
      assert Worker.action_for(3, true) == :reconnect
      assert Worker.action_for(4, true) == :reconnect
    end
  end

  describe "perform/1" do
    test "always returns :ok, whether or not the Discord bot is connected in this env" do
      assert :ok = Worker.perform(%Oban.Job{})
    end
  end
end
