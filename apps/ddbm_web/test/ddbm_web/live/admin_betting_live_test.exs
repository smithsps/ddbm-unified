defmodule DdbmWeb.AdminBettingLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Betting, Economy}

  @admin_id "betting-admin"
  @guild_id "betting-admin-guild"

  setup %{conn: conn} do
    previous_admins = Application.get_env(:ddbm_web, :admin_discord_ids)
    previous_guild = Application.get_env(:ddbm_discord, :guild_id)
    Application.put_env(:ddbm_web, :admin_discord_ids, @admin_id)
    Application.put_env(:ddbm_discord, :guild_id, @guild_id)

    on_exit(fn ->
      Application.put_env(:ddbm_web, :admin_discord_ids, previous_admins)
      Application.put_env(:ddbm_discord, :guild_id, previous_guild)
    end)

    {:ok, admin} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: @admin_id,
        discord_username: "admin"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", admin.id)

    %{conn: conn}
  end

  test "admin creates, locks, and cancels a market", %{conn: conn} do
    {:ok, view, _html} = live(conn, ~p"/admin/betting")

    view
    |> form("#admin-market-form",
      market: %{title: "Will the squad win?", subject_discord_id: "", locks_in: "10"}
    )
    |> render_submit()

    [match] = Betting.list_active_matches(@guild_id)
    assert has_element?(view, "#admin-match-#{match.id}")

    view
    |> element("#admin-match-#{match.id} button[phx-value-action='lock']")
    |> render_click()

    assert Betting.get_match!(match.id).state == "locked"

    view
    |> element("#admin-match-#{match.id} button[phx-value-action='cancel']")
    |> render_click()

    assert Betting.get_match!(match.id).state == "canceled"
    assert has_element?(view, "#admin-history-#{match.id}")
  end

  test "admin resolves a market and payouts complete", %{conn: conn} do
    {:ok, match} =
      Betting.open_match(%{
        guild_id: @guild_id,
        title: "Result market",
        created_by: "someone-else"
      })

    {:ok, _} = Betting.place_bet(match, "winner", "win", 100)
    {:ok, _} = Betting.place_bet(match, "loser", "lose", 100)
    {:ok, view, _html} = live(conn, ~p"/admin/betting")

    view
    |> element("#admin-match-#{match.id} button[phx-value-action='resolve_win']")
    |> render_click()

    assert %{state: "resolved", outcome: "win"} = Betting.get_match!(match.id)
    assert Economy.balance("winner") == 600
  end

  test "non-admin redirects", %{conn: conn} do
    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "not-betting-admin",
        discord_username: "member"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", user.id)

    assert {:error, {:live_redirect, %{to: "/dashboard"}}} = live(conn, ~p"/admin/betting")
  end
end
