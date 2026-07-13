defmodule DdbmWeb.DashboardLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Economy}
  alias Ddbm.Economy.Config

  setup %{conn: conn} do
    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "web-dash-1",
        discord_username: "dashuser"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", user.id)

    %{conn: conn, user: user}
  end

  test "claiming daily coins credits the balance once", %{conn: conn, user: user} do
    {:ok, view, _html} = live(conn, ~p"/dashboard")

    before = Economy.balance(user.discord_id)
    assert has_element?(view, "#claim-daily-button")

    view |> element("#claim-daily-button") |> render_click()

    assert Economy.balance(user.discord_id) == before + Config.daily_claim()
    # Button flips to the claimed/disabled state.
    assert has_element?(view, "#claim-daily-button[disabled]")
  end
end
