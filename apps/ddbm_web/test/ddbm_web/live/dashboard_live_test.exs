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

  test "member navigation includes betting and logout but not admin", %{conn: conn} do
    {:ok, view, _html} = live(conn, ~p"/dashboard")
    assert has_element?(view, "#nav-betting")
    assert has_element?(view, "#logout-link")
    refute has_element?(view, "#nav-admin")
  end

  test "admins see the admin navigation link", %{conn: conn, user: user} do
    previous = Application.get_env(:ddbm_web, :admin_discord_ids)
    Application.put_env(:ddbm_web, :admin_discord_ids, user.discord_id)
    on_exit(fn -> Application.put_env(:ddbm_web, :admin_discord_ids, previous) end)
    {:ok, view, _html} = live(conn, ~p"/dashboard")
    assert has_element?(view, "#nav-admin")
  end
end
