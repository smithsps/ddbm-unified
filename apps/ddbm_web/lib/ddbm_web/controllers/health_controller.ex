defmodule DdbmWeb.HealthController do
  use DdbmWeb, :controller

  def healthz(conn, _params) do
    report = Ddbm.Health.report()
    status = if report.status == :down, do: :service_unavailable, else: :ok

    json(conn |> put_status(status), %{status: if(report.status == :down, do: "down", else: "ok")})
  end

  def health(conn, _params) do
    report = Ddbm.Health.report()
    status = if report.status == :down, do: :service_unavailable, else: :ok
    json(conn |> put_status(status), report)
  end
end
