defmodule DdbmWeb.BettingLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Betting, Economy}
  alias Ddbm.Betting.RecordHolder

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

  test "shows the current user's bet on its active match card", %{conn: conn, user: user} do
    {:ok, match} =
      Betting.open_match(%{guild_id: @guild, title: "Visible bet", created_by: "someone-else"})

    {:ok, bet} = Betting.place_bet(match, user.discord_id, "lose", 75)
    {:ok, view, _html} = live(conn, ~p"/betting")

    assert has_element?(view, "#your-bet-#{bet.id}")
  end

  test "side select uses the selected match labels", %{conn: conn} do
    {:ok, _match} =
      Betting.open_match(%{
        guild_id: @guild,
        title: "1v1",
        created_by: "label-owner",
        option_win_label: "Simon",
        option_lose_label: "Vougz"
      })

    {:ok, view, _html} = live(conn, ~p"/betting")
    assert has_element?(view, "#bet-form option[value='win']", "Simon")
    assert has_element?(view, "#bet-form option[value='lose']", "Vougz")
  end

  test "shows champion suffixes only when a subject has a champion", %{conn: conn} do
    lock = DateTime.add(DateTime.utc_now(), 300, :second)

    {:ok, _} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "With champion",
        riot_game_id: "web-champion",
        locks_at: lock,
        subjects: [%{discord_user_id: "champ", display_name: "Voug", champion_id: 64}]
      })

    {:ok, _} =
      Betting.open_auto_match(%{
        guild_id: @guild,
        title: "Without champion",
        riot_game_id: "web-no-champion",
        locks_at: lock,
        subjects: [%{discord_user_id: "bare", display_name: "Bare"}]
      })

    {:ok, _view, html} = live(conn, ~p"/betting")
    assert html =~ "champ (Champion 64)"
    assert html =~ "Subject: bare ·"
  end

  test "shows persisted authoritative record holders and metrics", %{conn: conn} do
    %RecordHolder{}
    |> RecordHolder.changeset(%{
      guild_id: @guild,
      record: "oracle",
      user_id: "record-user",
      metric: 8_000,
      details: %{"recent_wins" => 8, "recent_picks" => 10}
    })
    |> Ddbm.Repo.insert!()

    {:ok, view, _html} = live(conn, ~p"/betting")
    assert has_element?(view, "#betting-record-oracle", "Betting Oracle")
    assert has_element?(view, "#betting-record-oracle", "record-user")
    assert has_element?(view, "#betting-record-oracle", "8/10 correct in latest picks")
  end
end
