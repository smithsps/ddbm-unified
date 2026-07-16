defmodule DdbmWeb.AdminEconomyLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Discord, Economy}

  @admin_id "economy-admin"
  @guild_id "economy-guild"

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

    {:ok, member} =
      Discord.upsert_member(%{
        discord_id: "target-member",
        guild_id: @guild_id,
        username: "target",
        display_name: "Target Member",
        discriminator: "0"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", admin.id)

    %{conn: conn, member: member}
  end

  test "admin selects a member, previews, and applies an adjustment", %{
    conn: conn,
    member: member
  } do
    {:ok, view, _html} = live(conn, ~p"/admin/economy")

    view
    |> element("#economy-member-search")
    |> render_keyup(%{"key" => "t", "value" => "Target"})

    assert has_element?(view, "#economy-member-#{member.discord_id}")

    view |> element("#economy-member-#{member.discord_id}") |> render_click()
    assert has_element?(view, "#selected-economy-member")

    view
    |> form("#admin-adjustment-form", adjustment: %{amount: "75", note: "Prize"})
    |> render_change()

    assert has_element?(view, "#resulting-balance-preview", "75 coins")

    view
    |> form("#admin-adjustment-form", adjustment: %{amount: "75", note: "Prize"})
    |> render_submit()

    assert Economy.balance(member.discord_id) == 75
    assert has_element?(view, ~s(#admin-adjustments [id^="admin-adjustment-"]))
  end

  test "an insufficient debit displays an error and leaves balance unchanged", %{
    conn: conn,
    member: member
  } do
    {:ok, view, _html} = live(conn, ~p"/admin/economy")
    view |> element("#economy-member-search") |> render_keyup(%{"query" => "Target"})
    view |> element("#economy-member-#{member.discord_id}") |> render_click()

    view
    |> form("#admin-adjustment-form", adjustment: %{amount: "-1", note: ""})
    |> render_submit()

    assert Economy.balance(member.discord_id) == 0
    assert has_element?(view, "#admin-adjustment-form")
  end

  test "a non-admin is redirected", %{conn: conn} do
    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "not-an-admin",
        discord_username: "member"
      })

    conn =
      conn
      |> Plug.Test.init_test_session(%{})
      |> Plug.Conn.put_session("user_id", user.id)

    assert {:error, {:live_redirect, %{to: "/dashboard"}}} = live(conn, ~p"/admin/economy")
  end
end
