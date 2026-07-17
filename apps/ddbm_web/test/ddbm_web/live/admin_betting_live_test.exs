defmodule DdbmWeb.AdminBettingLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Betting, Economy, Riot}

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
      market: %{title: "Will the squad win?", locks_in: "10"}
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

  test "admin creates a prop with custom labels", %{conn: conn} do
    {:ok, view, _html} = live(conn, ~p"/admin/betting")

    view
    |> form("#admin-market-form",
      market: %{
        type: "prop",
        title: "1v1?",
        locks_in: "10",
        option_win_label: "Simon",
        option_lose_label: "Vougz"
      }
    )
    |> render_submit()

    [match] = Betting.list_active_matches(@guild_id)
    assert %{option_win_label: "Simon", option_lose_label: "Vougz"} = match
    assert has_element?(view, "#admin-match-#{match.id} button", "Resolve Simon")
  end

  test "admin creates a League market for a linked subject", %{conn: conn} do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "league-subject", display_name: "Player"})

    {:ok, _} =
      Riot.create_account(link, %{
        puuid: "league-puuid",
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    {:ok, view, _html} = live(conn, ~p"/admin/betting")
    render_change(form(view, "#admin-market-form", market: %{type: "league"}))

    view
    |> form("#admin-market-form",
      market: %{type: "league", subject_discord_id: "league-subject", locks_in: "5"}
    )
    |> render_submit()

    [match] = Betting.list_active_matches(@guild_id)
    assert %{type: "league", auto_status: "searching", option_win_label: nil} = match
  end

  test "admin resolves a market and payouts complete", %{conn: conn} do
    {:ok, match} =
      Betting.open_match(%{
        guild_id: @guild_id,
        title: "Result market",
        created_by: "someone-else"
      })

    {:ok, _} = Betting.place_bet(match, @admin_id, "win", 100)
    {:ok, _} = Betting.place_bet(match, "loser", "lose", 100)
    {:ok, view, _html} = live(conn, ~p"/admin/betting")

    view
    |> element("#admin-match-#{match.id} button[phx-value-action='resolve_win']")
    |> render_click()

    assert %{state: "resolved", outcome: "win", confirmed_by: @admin_id} =
             Betting.get_match!(match.id)

    assert Economy.balance(@admin_id) == 600
  end

  test "resolve buttons remain available while confirmation is pending", %{conn: conn} do
    {:ok, match} =
      Betting.open_match(%{guild_id: @guild_id, title: "Pending", created_by: "creator"})

    {:ok, _} = Betting.place_bet(match, "creator", "win", 50)
    {:ok, :pending_confirmation, _} = Betting.resolve_match(match, "win", "creator")
    {:ok, view, _html} = live(conn, ~p"/admin/betting")

    assert has_element?(view, "#admin-match-#{match.id} button[phx-value-action='resolve_win']")
    assert has_element?(view, "#admin-match-#{match.id} button[phx-value-action='resolve_lose']")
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
