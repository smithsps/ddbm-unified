defmodule Ddbm.RoleMenusTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.RoleMenus
  alias Ddbm.RoleMenus.{Menu, Option}

  defp create_menu(attrs \\ %{}) do
    {:ok, menu} =
      %{guild_id: "42", channel_id: "555", title: "Chat Areas"}
      |> Map.merge(attrs)
      |> RoleMenus.create_menu()

    menu
  end

  describe "create_menu/1 and queries" do
    test "creates a menu with string ids and lists it with preloaded options" do
      menu = create_menu()

      assert menu.guild_id == "42"
      assert menu.channel_id == "555"
      assert menu.discord_message_id == nil

      assert [%Menu{} = listed] = RoleMenus.list_menus()
      assert listed.id == menu.id
      assert listed.options == []
    end

    test "get_menu!/1 raises for a missing id" do
      assert_raise Ecto.NoResultsError, fn -> RoleMenus.get_menu!(-1) end
    end

    test "create_menu/1 requires a title and channel" do
      assert {:error, changeset} = RoleMenus.create_menu(%{guild_id: "42"})
      assert %{channel_id: _, title: _} = errors_on(changeset)
    end
  end

  describe "options" do
    test "add_option/2 sets menu_id/role_id programmatically and orders by position" do
      menu = create_menu()

      {:ok, _} = RoleMenus.add_option(menu, %{role_id: 111, label: "Baker", emoji: "🥖"})
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "222", label: "Footballer"})

      reloaded = RoleMenus.get_menu!(menu.id)
      assert [first, second] = reloaded.options
      # Discord ids stored as strings.
      assert first.role_id == "111"
      assert first.emoji == "🥖"
      assert first.position == 0
      assert second.role_id == "222"
      assert second.emoji == nil
      assert second.position == 1
    end

    test "add_option/2 rejects a duplicate role in the same menu" do
      menu = create_menu()
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})

      assert {:error, changeset} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker2"})
      assert %{menu_id: _} = errors_on(changeset)
    end

    test "delete_option/1 removes it" do
      menu = create_menu()
      {:ok, option} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})

      assert {:ok, _} = RoleMenus.delete_option(option)
      assert RoleMenus.get_menu!(menu.id).options == []
    end

    test "get_option_by_role/2 finds the option" do
      menu = create_menu()
      {:ok, option} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})

      assert %Option{id: id} = RoleMenus.get_option_by_role(menu.id, "111")
      assert id == option.id
      assert RoleMenus.get_option_by_role(menu.id, "999") == nil
    end

    test "deleting a menu cascades to its options" do
      menu = create_menu()
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})

      {:ok, _} = RoleMenus.delete_menu(menu)
      assert Repo.aggregate(Option, :count) == 0
    end
  end

  describe "set_message_id/2 and get_menu_by_message_id/1" do
    test "stores the message id and finds the menu by it" do
      menu = create_menu()

      assert {:ok, updated} = RoleMenus.set_message_id(menu, 987_654)
      assert updated.discord_message_id == "987654"
      assert RoleMenus.get_menu_by_message_id("987654").id == menu.id
    end

    test "is a no-op (no broadcast) when the id is unchanged" do
      menu = create_menu()
      {:ok, stored} = RoleMenus.set_message_id(menu, "987654")

      RoleMenus.subscribe()
      assert {:ok, _} = RoleMenus.set_message_id(stored, "987654")
      refute_receive {:menu_changed, _}, 100
    end
  end

  describe "broadcast" do
    test "create/update/add_option/delete_option/set_message_id broadcast {:menu_changed, id}" do
      RoleMenus.subscribe()

      menu = create_menu()
      assert_receive {:menu_changed, menu_id}
      assert menu_id == menu.id

      {:ok, _} = RoleMenus.update_menu(menu, %{title: "Renamed"})
      assert_receive {:menu_changed, ^menu_id}

      {:ok, option} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})
      assert_receive {:menu_changed, ^menu_id}

      {:ok, _} = RoleMenus.delete_option(option)
      assert_receive {:menu_changed, ^menu_id}

      {:ok, _} = RoleMenus.set_message_id(menu, "5")
      assert_receive {:menu_changed, ^menu_id}
    end
  end
end
