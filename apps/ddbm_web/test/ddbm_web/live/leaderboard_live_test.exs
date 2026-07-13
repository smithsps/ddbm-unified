defmodule DdbmWeb.LeaderboardLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Economy}

  setup %{conn: conn} do
    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "lb-user-1",
        discord_username: "lbuser"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", user.id)

    %{conn: conn, user: user}
  end

  test "coins tab renders the balance + P/L ranking", %{conn: conn, user: user} do
    # A betting movement so the P/L column has a nonzero value.
    {:ok, _} = Economy.debit(user.discord_id, 100, "bet_stake", "bet-x")
    {:ok, _} = Economy.credit(user.discord_id, 250, "bet_payout", "bet-x")

    {:ok, view, _html} = live(conn, ~p"/tokens/leaderboard")

    html = view |> element("#coins-tab") |> render_click()

    assert html =~ "coin-leaderboard"
    assert html =~ "Bet P/L"
    # Net betting P/L = -100 + 250 = +150.
    assert html =~ "+150"
  end
end
