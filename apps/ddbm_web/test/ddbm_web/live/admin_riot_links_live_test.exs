defmodule DdbmWeb.AdminRiotLinksLiveTest do
  use DdbmWeb.ConnCase, async: false

  import Phoenix.LiveViewTest
  alias Ddbm.{Accounts, Discord, Riot}
  alias Ddbm.Riot.Client

  @admin_id "admin-user-1"

  setup %{conn: conn} do
    previous_admins = Application.get_env(:ddbm_web, :admin_discord_ids)
    previous_guild = Application.get_env(:ddbm_discord, :guild_id)
    Application.put_env(:ddbm_web, :admin_discord_ids, @admin_id)
    Application.put_env(:ddbm_discord, :guild_id, "test-guild")

    on_exit(fn ->
      Application.put_env(:ddbm_web, :admin_discord_ids, previous_admins)
      Application.put_env(:ddbm_discord, :guild_id, previous_guild)
    end)

    {:ok, user} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: @admin_id,
        discord_username: "admin"
      })

    conn = conn |> Plug.Test.init_test_session(%{}) |> Plug.Conn.put_session("user_id", user.id)

    {:ok, member} =
      Discord.upsert_member(%{
        discord_id: "123",
        username: "alice-discord",
        display_name: "Alice Discord",
        discriminator: "0",
        guild_id: "test-guild"
      })

    %{conn: conn, member: member}
  end

  test "admin verifies and creates an account with canonical Riot ID", %{conn: conn} do
    Req.Test.stub(Client, fn conn ->
      Req.Test.json(conn, %{"puuid" => "p1", "gameName" => "Alice", "tagLine" => "NA1"})
    end)

    {:ok, view, _} = live(conn, ~p"/admin/riot-links")
    select_member(view)

    view
    |> form("#riot-link-form",
      link: %{display_name: "Alice Bets", game_name: "alice", tag_line: "na1", platform_id: "NA1"}
    )
    |> render_submit()

    [link] = Riot.list_links()
    assert link.discord_user_id == "123"
    assert [%{puuid: "p1", game_name: "Alice", tag_line: "NA1"}] = link.accounts
    assert has_element?(view, "#riot-account-#{hd(link.accounts).id}")
  end

  test "admin renames a link and duplicate labels show an error", %{conn: conn} do
    {link, _account} = account!()
    {:ok, _other} = Riot.upsert_link(%{discord_user_id: "456", display_name: "Other"})
    {:ok, view, _} = live(conn, ~p"/admin/riot-links")

    view |> element("#edit-link-#{link.id}") |> render_click()
    assert has_element?(view, "#rename-link-form-#{link.id}")

    view
    |> form("#rename-link-form-#{link.id}", rename: %{display_name: "Renamed"})
    |> render_submit()

    assert Riot.get_link!(link.id).display_name == "Renamed"
    assert has_element?(view, "#riot-link-#{link.id} h3", "Renamed")

    view |> element("#edit-link-#{link.id}") |> render_click()

    view
    |> form("#rename-link-form-#{link.id}", rename: %{display_name: "Other"})
    |> render_submit()

    assert Riot.get_link!(link.id).display_name == "Renamed"
    assert has_element?(view, "#rename-link-form-#{link.id}")
    assert has_element?(view, "#flash-error")
  end

  test "admin adds another Riot account directly to an existing link", %{conn: conn} do
    {link, _account} = account!()

    Req.Test.stub(Client, fn conn ->
      assert conn.request_path == "/riot/account/v1/accounts/by-riot-id/Other/EUW"
      Req.Test.json(conn, %{"puuid" => "p2", "gameName" => "Other", "tagLine" => "EUW"})
    end)

    {:ok, view, _} = live(conn, ~p"/admin/riot-links")
    view |> element("#show-add-account-#{link.id}") |> render_click()
    assert has_element?(view, "#add-account-form-#{link.id}")

    view
    |> form("#add-account-form-#{link.id}",
      account: %{game_name: "Other", tag_line: "EUW", platform_id: "EUW1"}
    )
    |> render_submit()

    refreshed = Riot.get_link!(link.id)
    added = Enum.find(refreshed.accounts, &(&1.puuid == "p2"))
    assert added.game_name == "Other"
    assert added.platform_id == "EUW1"
    assert has_element?(view, "#riot-account-#{added.id}")
  end

  test "privacy turns watch off and hidden accounts reject watch", %{conn: conn} do
    {link, account} = account!()
    {:ok, view, _} = live(conn, ~p"/admin/riot-links")
    view |> element("#watch-account-#{account.id}") |> render_click()
    assert Riot.get_account!(account.id).auto_watch
    view |> element("#privacy-account-#{account.id}") |> render_click()
    hidden = Riot.get_account!(account.id)
    assert hidden.privacy_hidden
    refute hidden.auto_watch
    view |> element("#watch-account-#{account.id}") |> render_click()
    refute Riot.get_account!(account.id).auto_watch
    assert has_element?(view, "#riot-link-#{link.id}")
  end

  test "migrated PUUID-only accounts can refresh", %{conn: conn} do
    {_link, account} = account!(game_name: nil, tag_line: nil)

    Req.Test.stub(Client, fn conn ->
      Req.Test.json(conn, %{"puuid" => "p1", "gameName" => "Canonical", "tagLine" => "TAG"})
    end)

    {:ok, view, _} = live(conn, ~p"/admin/riot-links")
    view |> element("#refresh-account-#{account.id}") |> render_click()
    assert %{game_name: "Canonical", tag_line: "TAG"} = Riot.get_account!(account.id)
  end

  test "admin can correct a migrated account platform", %{conn: conn} do
    {_link, account} = account!()
    {:ok, view, _} = live(conn, ~p"/admin/riot-links")

    view
    |> form("#platform-form-account-#{account.id}", %{platform_id: "EUW1"})
    |> render_change()

    assert %{platform_id: "EUW1", regional_route: "EUROPE"} = Riot.get_account!(account.id)
  end

  test "watch cap is shown and link enablement cannot exceed it", %{conn: conn} do
    previous = Application.get_env(:ddbm, :riot_auto_watch_limit)
    Application.put_env(:ddbm, :riot_auto_watch_limit, 1)
    on_exit(fn -> Application.put_env(:ddbm, :riot_auto_watch_limit, previous) end)
    {_link, account} = account!()
    {:ok, _} = Riot.set_auto_watch(account, true)

    {:ok, second} =
      Riot.upsert_link(%{discord_user_id: "456", display_name: "Second", enabled: false})

    {:ok, _} =
      Riot.create_account(second, %{
        puuid: "p2",
        platform_id: "NA1",
        regional_route: "AMERICAS",
        auto_watch: true
      })

    {:ok, view, _} = live(conn, ~p"/admin/riot-links")
    assert has_element?(view, "#riot-watch-budget", "1 / 1")
    view |> element("#toggle-link-#{second.id}") |> render_click()
    refute Riot.get_link!(second.id).enabled
  end

  test "delete account and link controls cascade", %{conn: conn} do
    {link, account} = account!()
    {:ok, view, _} = live(conn, ~p"/admin/riot-links")
    view |> element("#delete-account-#{account.id}") |> render_click()
    assert Riot.get_link!(link.id).accounts == []
    view |> element("#delete-link-#{link.id}") |> render_click()
    assert Riot.list_links() == []
  end

  test "non-admin redirects", %{conn: conn} do
    {:ok, other} =
      Accounts.create_or_update_user_from_discord(%{
        discord_id: "not-admin",
        discord_username: "other"
      })

    conn = conn |> Plug.Test.init_test_session(%{}) |> Plug.Conn.put_session("user_id", other.id)
    assert {:error, {:live_redirect, %{to: "/dashboard"}}} = live(conn, ~p"/admin/riot-links")
  end

  defp select_member(view) do
    view |> form("#riot-member-search-form", query: "Ali") |> render_change()
    view |> element("#select-riot-member-123") |> render_click()
  end

  defp account!(opts \\ []) do
    {:ok, link} = Riot.upsert_link(%{discord_user_id: "123", display_name: "Alice Bets"})

    {:ok, account} =
      Riot.create_account(link, %{
        puuid: "p1",
        game_name: Keyword.get(opts, :game_name, "Alice"),
        tag_line: Keyword.get(opts, :tag_line, "NA1"),
        platform_id: "NA1",
        regional_route: "AMERICAS"
      })

    {link, account}
  end
end
