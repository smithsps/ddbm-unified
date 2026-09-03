defmodule DdbmWeb.HealthControllerTest do
  use DdbmWeb.ConnCase, async: false

  alias Ddbm.Health

  setup do
    if :ets.whereis(:ddbm_health) != :undefined do
      :ets.delete_all_objects(:ddbm_health)
    end

    :ok
  end

  test "GET /healthz returns 200 until the down grace expires", %{conn: conn} do
    assert %{"status" => "ok"} = conn |> get(~p"/healthz") |> json_response(200)

    Health.put(:last_verdict, :wedged)
    Health.put(:down_since, System.system_time(:second) - 2)
    assert %{"status" => "down"} = conn |> get(~p"/healthz") |> json_response(503)
  end

  test "GET /health returns the report and uses 503 when down", %{conn: conn} do
    Health.put(:last_verdict, :wedged)
    Health.put(:down_since, System.system_time(:second) - 2)
    Health.put(:last_check_at, 123)

    response = conn |> get(~p"/health") |> json_response(503)
    assert response["status"] == "down"
    assert response["last_check_at"] == 123
    assert Map.has_key?(response, "gateway_event_age_s")
    assert Map.has_key?(response, "detail")
  end
end
