defmodule Ddbm.Workers.GatewayHealthCheckWorkerTest do
  use ExUnit.Case, async: true

  alias Ddbm.Workers.HealthCheckWorker, as: Worker

  describe "rest_verdict/1" do
    test "classifies every REST signal combination" do
      assert Worker.rest_verdict(%{
               self_get: :ok,
               ratelimiter_state: :unknown,
               discord_reachable?: false
             }) == :ok

      assert Worker.rest_verdict(%{
               self_get: {:error, :failed},
               ratelimiter_state: :global_limit,
               discord_reachable?: true
             }) == :rate_limited

      assert Worker.rest_verdict(%{
               self_get: {:error, :failed},
               ratelimiter_state: :unknown,
               discord_reachable?: false
             }) == :discord_down

      assert Worker.rest_verdict(%{
               self_get: {:error, :failed},
               ratelimiter_state: :unknown,
               discord_reachable?: true
             }) == :wedged
    end
  end

  describe "gateway probe classification" do
    test "treats a timeout and empty shard result as one unhealthy tick" do
      assert Worker.gateway_verdict_for(:timeout, false) == :gateway_wedged
      assert Worker.gateway_verdict_for({:ok, %{}}, false) == :gateway_wedged
      assert Worker.gateway_verdict_for({:ok, %{0 => 42}}, false) == :ok
    end
  end

  describe "repair_action/5" do
    test "requires the appropriate streak, cooldown, and prior repair" do
      assert Worker.repair_action(:wedged, 2, false, true, true) == :noop
      assert Worker.repair_action(:wedged, 3, false, false, true) == :noop
      assert Worker.repair_action(:gateway_wedged, 3, false, true, true) == :repair_gateway
      assert Worker.repair_action(:wedged, 3, false, true, true) == :restart_ratelimiter
      assert Worker.repair_action(:wedged, 6, true, true, true) == :stop_app
      assert Worker.repair_action(:discord_down, 10, true, true, true) == :noop
    end
  end

  describe "perform/1" do
    test "always returns :ok, whether or not the Discord bot is connected in this env" do
      assert :ok = Worker.perform(%Oban.Job{})
    end
  end
end
