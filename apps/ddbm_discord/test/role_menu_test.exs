defmodule DdbmDiscord.RoleMenuTest do
  @moduledoc "Covers the shared role-menu launcher and its private, edit-in-place panel."

  use DdbmDiscord.DataCase, async: false

  alias Ddbm.RoleMenus
  alias DdbmDiscord.{Consumer, GuildRoleProvider, RoleMenuBoard, RoleMenuView, RolePanelTracker}

  @message_id 987_654

  setup :set_mox_global

  defp create_menu do
    {:ok, menu} =
      RoleMenus.create_menu(%{guild_id: "42", channel_id: "555", title: "Chat Areas"})

    menu
  end

  defp click(custom_id, roles, components \\ []) do
    interaction = %{
      type: 3,
      user: nil,
      guild_id: 42,
      member: %{user_id: 800, roles: roles},
      message: %{id: @message_id, components: components},
      data: %{custom_id: custom_id}
    }

    Consumer.handle_event({:INTERACTION_CREATE, interaction, nil})
  end

  describe "GuildRoleProvider" do
    test "returns assignable roles by hierarchy and excludes managed roles and @everyone" do
      expect(DiscordApiMock, :guild_roles, fn 42 ->
        {:ok,
         [
           %{id: 42, name: "@everyone", position: 0, managed: false},
           %{id: 111, name: "Baker", position: 2, managed: false},
           %{id: 222, name: "Bot integration", position: 3, managed: true},
           %{id: 333, name: "Footballer", position: 1, managed: false}
         ]}
      end)

      assert {:ok, roles} = GuildRoleProvider.list_roles("42")

      assert roles == [
               %{id: "111", name: "Baker", position: 2},
               %{id: "333", name: "Footballer", position: 1}
             ]
    end
  end

  describe "RoleMenuBoard" do
    setup do
      start_supervised!(RoleMenuBoard)

      test_pid = self()

      stub(DiscordApiMock, :create_message, fn channel_id, opts ->
        send(test_pid, {:create_message, channel_id, opts})
        {:ok, %{id: @message_id}}
      end)

      stub(DiscordApiMock, :edit_message, fn channel_id, message_id, opts ->
        send(test_pid, {:edit_message, channel_id, message_id, opts})
        {:ok, %{id: message_id}}
      end)

      :ok
    end

    test "posts once and keeps one launcher button when the menu changes" do
      menu = create_menu()

      assert_receive {:create_message, 555, create_opts}, 2_000
      assert [embed] = create_opts[:embeds]
      assert embed.title == "Chat Areas"
      assert_launcher(create_opts[:components], menu.id)

      wait_until(fn -> RoleMenus.get_menu(menu.id).discord_message_id == "#{@message_id}" end)

      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker", emoji: "🥖"})
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "222", label: "Footballer"})
      {:ok, _} = RoleMenus.post_menu(RoleMenus.get_menu(menu.id))

      assert {555, @message_id, opts} = drain_edits()
      description = opts[:embeds] |> hd() |> Map.fetch!(:description)
      assert description =~ "<@&111>"
      assert description =~ "<@&222>"
      assert_launcher(opts[:components], menu.id)
    end

    test "continues rendering later menus after one render raises" do
      {:ok, calls} = Agent.start_link(fn -> [:raise, :ok] end)
      test_pid = self()

      stub(DiscordApiMock, :create_message, fn channel_id, opts ->
        case Agent.get_and_update(calls, fn [result | rest] -> {result, rest} end) do
          :raise ->
            send(test_pid, :first_create_attempted)
            raise "boom"

          :ok ->
            send(test_pid, {:create_message, channel_id, opts})
            {:ok, %{id: @message_id}}
        end
      end)

      _first_menu = create_menu()

      assert_receive :first_create_attempted, 2_000
      assert Process.alive?(Process.whereis(RoleMenuBoard))

      _second_menu = create_menu()

      assert_receive {:create_message, 555, _opts}, 2_000
      assert Process.alive?(Process.whereis(RoleMenuBoard))
    end
  end

  describe "RoleMenuBoard startup reconciliation" do
    test "refreshes an existing Discord message when the bot starts" do
      menu = create_menu()
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})
      {:ok, _} = RoleMenus.set_message_id(menu, @message_id)

      test_pid = self()

      expect(DiscordApiMock, :edit_message, fn 555, @message_id, opts ->
        send(test_pid, {:startup_edit, opts})
        {:ok, %{id: @message_id}}
      end)

      start_supervised!(RoleMenuBoard)

      assert_receive {:startup_edit, opts}, 2_000
      assert opts[:embeds] |> hd() |> Map.fetch!(:description) =~ "<@&111>"
      assert_launcher(opts[:components], menu.id)
    end
  end

  defp assert_launcher([row], menu_id) do
    assert [button] = row.components
    assert button.label == "⚙️ Manage my roles"
    assert button.custom_id == "rr:open:#{menu_id}"
  end

  defp drain_edits(acc \\ nil) do
    receive do
      {:edit_message, channel_id, message_id, opts} -> drain_edits({channel_id, message_id, opts})
    after
      300 -> acc || flunk("no edit_message received")
    end
  end

  describe "RoleMenuInteractions" do
    setup do
      start_supervised!(RolePanelTracker)
      menu = create_menu()
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "111", label: "Baker"})
      {:ok, _} = RoleMenus.add_option(menu, %{role_id: "222", label: "Footballer"})
      %{menu: RoleMenus.get_menu(menu.id)}
    end

    test "opens an ephemeral panel showing the member's current roles", %{menu: menu} do
      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 4
        assert response.data.flags == 64
        assert response.data.content =~ "Chat Areas"
        assert [baker, footballer] = buttons(response.data.components)
        assert baker.label == "✅ Baker"
        assert baker.style == RoleMenuView.held_style()
        assert footballer.label == "▫️ Footballer"
        {:ok}
      end)

      click("rr:open:#{menu.id}", [111])
    end

    test "opening again removes the member's previous ephemeral panel", %{menu: menu} do
      expect(DiscordApiMock, :create_interaction_response, 2, fn _interaction, response ->
        assert response.type == 4
        {:ok}
      end)

      expect(DiscordApiMock, :delete_interaction_response, fn previous ->
        assert previous.member.user_id == 800
        {:ok}
      end)

      click("rr:open:#{menu.id}", [])
      click("rr:open:#{menu.id}", [])
    end

    test "adds a role and updates the private panel in place", %{menu: menu} do
      components = RoleMenuView.panel_components(menu, [])
      expect(DiscordApiMock, :add_member_role, fn 42, 800, "111" -> {:ok} end)

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        refute Map.has_key?(response.data, :flags)
        assert [baker, _] = buttons(response.data.components)
        assert baker.label == "✅ Baker"
        {:ok}
      end)

      click("rr:tog:#{menu.id}:111", [], components)
    end

    test "removes a role based on panel state even if member roles are stale", %{menu: menu} do
      components = RoleMenuView.panel_components(menu, ["111"])
      expect(DiscordApiMock, :remove_member_role, fn 42, 800, "111" -> {:ok} end)

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        assert [baker, _] = buttons(response.data.components)
        assert baker.label == "▫️ Baker"
        {:ok}
      end)

      click("rr:tog:#{menu.id}:111", [], components)
    end

    test "keeps the displayed state and reports an API failure", %{menu: menu} do
      components = RoleMenuView.panel_components(menu, [])
      expect(DiscordApiMock, :add_member_role, fn 42, 800, "111" -> {:error, :forbidden} end)

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        assert response.data.content =~ "couldn't update"
        assert [baker, _] = buttons(response.data.components)
        assert baker.label == "▫️ Baker"
        {:ok}
      end)

      click("rr:tog:#{menu.id}:111", [], components)
    end

    test "rejects a role that is no longer in the menu", %{menu: menu} do
      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        refute Map.has_key?(response.data, :flags)
        assert response.data.content =~ "no longer available"
        {:ok}
      end)

      click("rr:tog:#{menu.id}:999", [])
    end

    test "rejects a toggle with no guild", %{menu: menu} do
      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        assert response.data.content =~ "inside the server"
        {:ok}
      end)

      interaction = %{
        type: 3,
        user: nil,
        guild_id: nil,
        member: %{user_id: 800, roles: []},
        message: %{id: @message_id, components: RoleMenuView.panel_components(menu, [])},
        data: %{custom_id: "rr:tog:#{menu.id}:111"}
      }

      Consumer.handle_event({:INTERACTION_CREATE, interaction, nil})
    end
  end

  defp buttons(rows), do: Enum.flat_map(rows, & &1.components)

  defp wait_until(fun, timeout \\ 2_000) do
    wait_until_deadline(fun, System.monotonic_time(:millisecond) + timeout)
  end

  defp wait_until_deadline(fun, deadline) do
    cond do
      fun.() -> :ok
      System.monotonic_time(:millisecond) > deadline -> flunk("condition never became true")
      true -> Process.sleep(20) && wait_until_deadline(fun, deadline)
    end
  end
end
