defmodule DdbmWeb.TokensLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.Accounts

  test "tabs patch between leaderboard and log", %{conn: conn} do
    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "tokens-tab-user",
        discord_username: "tokens"
      })

    conn = conn |> Plug.Test.init_test_session(%{}) |> Plug.Conn.put_session("user_id", user.id)
    {:ok, view, _html} = live(conn, ~p"/tokens/leaderboard")
    assert has_element?(view, "#leaderboard-type-tabs")
    view |> element("#tokens-tabs a[href='/tokens/log']") |> render_click()
    assert has_element?(view, "#transactions") or has_element?(view, "#transaction-view-tabs")
  end
end
