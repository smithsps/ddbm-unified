defmodule DdbmWeb.BettingLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Betting, Economy}

  @guild "test-guild-1"

  setup %{conn: conn} do
    # Pin the guild the LiveView reads at mount so created matches are visible.
    prev = Application.get_env(:ddbm_discord, :guild_id)
    Application.put_env(:ddbm_discord, :guild_id, @guild)
    on_exit(fn -> Application.put_env(:ddbm_discord, :guild_id, prev) end)

    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "web-user-1",
        discord_username: "webuser"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", user.id)

    %{conn: conn, user: user}
  end

  test "placing a bet through the form escrows the stake", %{conn: conn, user: user} do
    {:ok, match} =
      Betting.open_match(%{guild_id: @guild, title: "Will they win?", created_by: "someone-else"})

    {:ok, view, _html} = live(conn, ~p"/betting")

    before = Economy.balance(user.discord_id)

    view
    |> form("#bet-form", bet: %{match_id: to_string(match.id), side: "win", amount: "100"})
    |> render_submit()

    # Synchronize: place_bet broadcast a {:match_changed, ...} the view reloads
    # on; drain it before the test exits so no DB query is killed mid-flight
    # (a killed query can hold SQLite's write lock into the next test's setup).
    _ = render(view)

    assert Economy.balance(user.discord_id) == before - 100
    assert Betting.get_user_bet(match.id, user.discord_id).amount == 100
  end
end
