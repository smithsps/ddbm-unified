defmodule DdbmWeb.LogLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias Ddbm.{Accounts, Discord, Tokens}

  @admin_id "log-admin"
  @guild_id "log-guild"

  setup %{conn: conn} do
    previous_admins = Application.get_env(:ddbm_web, :admin_discord_ids)
    previous_guild = Application.get_env(:ddbm_discord, :guild_id)
    Application.put_env(:ddbm_web, :admin_discord_ids, @admin_id)
    Application.put_env(:ddbm_discord, :guild_id, @guild_id)

    on_exit(fn ->
      Application.put_env(:ddbm_web, :admin_discord_ids, previous_admins)
      Application.put_env(:ddbm_discord, :guild_id, previous_guild)
    end)

    {:ok, admin} = create_user(@admin_id, "admin")
    {:ok, non_admin} = create_user("log-member", "member")
    {:ok, target} = create_member("target-user", "Target Person")
    {:ok, other} = create_member("other-user", "Other Person")

    admin_conn = log_in(conn, admin)

    %{conn: admin_conn, non_admin: non_admin, target: target, other: other}
  end

  test "admin filters by a selected member and clearing restores the prior view mode", %{
    conn: conn,
    target: target,
    other: other
  } do
    {:ok, target_received} = transaction(other.discord_id, target.discord_id)
    {:ok, target_sent} = transaction(target.discord_id, other.discord_id)
    {:ok, unrelated} = transaction(other.discord_id, "someone-else")

    {:ok, view, _html} = live(conn, ~p"/tokens/log")
    view |> element(~s(button[phx-value-mode="all_transactions"])) |> render_click()

    view |> element("#log-member-search") |> render_keyup(%{"query" => "Target"})
    assert has_element?(view, "#log-member-#{target.discord_id}")

    view |> element("#log-member-#{target.discord_id}") |> render_click()

    assert has_element?(view, "#selected-log-member")
    assert has_element?(view, "#transaction-#{target_received.id}")
    assert has_element?(view, "#transaction-#{target_sent.id}")
    refute has_element?(view, "#transaction-#{unrelated.id}")

    view |> element("#clear-log-member") |> render_click()

    refute has_element?(view, "#selected-log-member")
    assert has_element?(view, "#transaction-#{unrelated.id}")
  end

  test "admin member search accepts the browser keyup payload", %{conn: conn, target: target} do
    {:ok, view, _html} = live(conn, ~p"/tokens/log")
    view |> element(~s(button[phx-value-mode="all_transactions"])) |> render_click()

    view
    |> element("#log-member-search")
    |> render_keyup(%{"key" => "t", "value" => "Target"})

    assert has_element?(view, "#log-member-#{target.discord_id}")
  end

  test "selecting and clearing the member filter reset pagination", %{
    conn: conn,
    target: target,
    other: other
  } do
    Enum.each(1..21, fn _ -> {:ok, _} = transaction(other.discord_id, "unrelated") end)
    {:ok, target_transaction} = transaction(other.discord_id, target.discord_id)

    {:ok, view, _html} = live(conn, ~p"/tokens/log")
    view |> element(~s(button[phx-value-mode="all_transactions"])) |> render_click()
    view |> element(~s(button[phx-click="next_page"])) |> render_click()

    view |> element("#log-member-search") |> render_keyup(%{"query" => "Target"})
    view |> element("#log-member-#{target.discord_id}") |> render_click()
    assert has_element?(view, "#transaction-#{target_transaction.id}")

    view |> element("#clear-log-member") |> render_click()
    assert has_element?(view, "button[phx-click=\"next_page\"]:not([disabled])")
  end

  test "non-admin cannot see or forge member-filter events", %{
    conn: conn,
    non_admin: non_admin,
    target: target
  } do
    conn = log_in(conn, non_admin)
    {:ok, view, _html} = live(conn, ~p"/tokens/log")

    refute has_element?(view, "#log-admin-member-filter")

    render_click(view, "select_log_member", %{"member_id" => target.discord_id})
    refute has_element?(view, "#selected-log-member")

    render_keyup(view, "search_log_members", %{"query" => "Target"})
    refute has_element?(view, "#log-member-results")

    render_click(view, "clear_log_member", %{})
    refute has_element?(view, "#selected-log-member")
  end

  defp create_user(discord_id, username) do
    Accounts.create_or_update_user_from_discord(%{
      discord_id: discord_id,
      discord_username: username
    })
  end

  defp create_member(discord_id, display_name) do
    Discord.upsert_member(%{
      discord_id: discord_id,
      guild_id: @guild_id,
      username: discord_id,
      display_name: display_name,
      discriminator: "0"
    })
  end

  defp transaction(sender_id, receiver_id) do
    Tokens.create_transaction(%{
      sender_user_id: sender_id,
      user_id: receiver_id,
      token: "carry",
      amount: 1,
      source: "test"
    })
  end

  defp log_in(conn, user) do
    conn
    |> Plug.Test.init_test_session(%{})
    |> Plug.Conn.put_session("user_id", user.id)
  end
end
