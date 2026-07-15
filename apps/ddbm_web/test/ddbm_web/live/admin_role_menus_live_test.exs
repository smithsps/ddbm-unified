defmodule DdbmWeb.TestRoleProvider do
  @behaviour Ddbm.RoleMenus.RoleProvider

  @impl true
  def list_roles(_guild_id) do
    {:ok,
     [
       %{id: "111", name: "Baker", position: 2},
       %{id: "222", name: "Footballer", position: 1}
     ]}
  end
end

defmodule DdbmWeb.AdminRoleMenusLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.Accounts
  alias Ddbm.RoleMenus

  @admin_id "admin-user-1"

  setup %{conn: conn} do
    prev = Application.get_env(:ddbm_web, :admin_discord_ids)
    previous_provider = Application.get_env(:ddbm, :role_menu_role_provider)
    Application.put_env(:ddbm_web, :admin_discord_ids, @admin_id)
    Application.put_env(:ddbm, :role_menu_role_provider, DdbmWeb.TestRoleProvider)

    on_exit(fn ->
      Application.put_env(:ddbm_web, :admin_discord_ids, prev)
      Application.put_env(:ddbm, :role_menu_role_provider, previous_provider)
    end)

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

  test "an admin can create a menu and add an option", %{conn: conn} do
    {:ok, view, _html} = live(conn, ~p"/admin/role-menus")

    view
    |> form("#role-menu-form", menu: %{channel_id: "555", title: "Chat Areas", description: ""})
    |> render_submit()

    assert [menu] = RoleMenus.list_menus()
    assert menu.channel_id == "555"
    assert menu.title == "Chat Areas"
    assert has_element?(view, "#role-menu-#{menu.id}")
    assert has_element?(view, "select[name='option[role_id]'] option[value='111']", "Baker")

    view
    |> form("#add-option-form-#{menu.id}",
      menu_id: menu.id,
      option: %{role_id: "111", label: "", emoji: "🥖"}
    )
    |> render_submit()

    reloaded = RoleMenus.get_menu!(menu.id)
    assert [option] = reloaded.options
    assert option.role_id == "111"
    assert option.label == "Baker"
    assert has_element?(view, "#role-option-#{option.id}")
  end

  test "delete removes a menu", %{conn: conn} do
    {:ok, menu} =
      RoleMenus.create_menu(%{guild_id: "42", channel_id: "555", title: "Chat Areas"})

    {:ok, view, _html} = live(conn, ~p"/admin/role-menus")

    view |> element("#delete-menu-#{menu.id}") |> render_click()

    assert RoleMenus.list_menus() == []
    assert has_element?(view, "#no-role-menus")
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

    assert {:error, {:live_redirect, %{to: "/dashboard"}}} = live(conn, ~p"/admin/role-menus")
  end
end
