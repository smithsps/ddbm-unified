defmodule DdbmWeb.AdminRiotLinksLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.Accounts
  alias Ddbm.Lolstats

  @admin_id "admin-user-1"

  setup %{conn: conn} do
    prev = Application.get_env(:ddbm_web, :admin_discord_ids)
    Application.put_env(:ddbm_web, :admin_discord_ids, @admin_id)
    on_exit(fn -> Application.put_env(:ddbm_web, :admin_discord_ids, prev) end)

    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: @admin_id,
        discord_username: "admin"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", user.id)

    %{conn: conn, user: user}
  end

  test "an admin can add a link through the form", %{conn: conn} do
    {:ok, view, _html} = live(conn, ~p"/admin/riot-links")

    view
    |> form("#riot-link-form", link: %{discord_user_id: "123", display_name: "Alice"})
    |> render_submit()

    assert [link] = Lolstats.list_links()
    assert link.discord_user_id == "123"
    assert link.display_name == "Alice"
    assert has_element?(view, "#riot-link-#{link.id}")
  end

  test "toggle and delete manage the link", %{conn: conn} do
    {:ok, link} = Lolstats.upsert_link(%{discord_user_id: "123", display_name: "Alice"})
    {:ok, view, _html} = live(conn, ~p"/admin/riot-links")

    view |> element("#toggle-link-#{link.id}") |> render_click()
    refute Lolstats.get_link!(link.id).enabled

    view |> element("#delete-link-#{link.id}") |> render_click()
    assert Lolstats.list_links() == []
    assert has_element?(view, "#no-riot-links")
  end

  test "a non-admin is redirected away", %{conn: conn} do
    {:ok, other} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "not-admin",
        discord_username: "pleb"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", other.id)

    assert {:error, {:live_redirect, %{to: "/dashboard"}}} = live(conn, ~p"/admin/riot-links")
  end
end
