defmodule DdbmDiscord.BetInteractionsTest do
  @moduledoc """
  Drives the button → modal → `Betting.place_bet/4` interaction round-trip
  through `Consumer.handle_event/1`, asserting on the responses sent through
  the `DiscordApi` seam and on the resulting ledger/bet state.
  """

  # SQLite cannot take concurrent writers, so DB-touching tests stay sync.
  use DdbmDiscord.DataCase, async: false

  alias Ddbm.{Betting, BettingNotifications}
  alias Ddbm.Economy
  alias DdbmDiscord.Consumer
  alias DdbmDiscord.Commands.Bet, as: BetCommand
  alias DdbmDiscord.MarketMessage

  @creator "900000001"
  @bettor 900_000_002
  @other 900_000_003

  defp open_match(attrs \\ %{}) do
    {:ok, match} =
      %{guild_id: "42", title: "ranked promos", created_by: @creator}
      |> Map.merge(attrs)
      |> Betting.open_match()

    match
  end

  defp click(custom_id, user_id, guild_id \\ 42) do
    Consumer.handle_event(
      {:INTERACTION_CREATE, button_interaction(custom_id, user_id, guild_id), nil}
    )
  end

  defp submit_amount(match, side, user_id, value) do
    interaction =
      modal_interaction(
        "betmodal:#{match.id}:#{side}",
        user_id,
        MarketMessage.amount_input_id(),
        value
      )

    Consumer.handle_event({:INTERACTION_CREATE, interaction, nil})
  end

  defp expect_ephemeral_reply(test) do
    expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
      assert response.type == 4
      assert response.data.flags == 64
      test.(response.data.content)
      {:ok}
    end)
  end

  describe "bet buttons" do
    test "clicking Bet WIN responds with an ephemeral bet builder" do
      match = open_match()

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 4
        assert response.data.flags == 64
        assert response.data.content =~ "Betting on **YES** • Match ##{match.id}"
        assert length(response.data.components) == 2
        assert length(Enum.at(response.data.components, 0).components) == 5
        assert length(Enum.at(response.data.components, 1).components) == 4
        {:ok}
      end)

      click("bet:#{match.id}:win", @bettor)
    end

    test "denomination click updates the builder with a stateless id" do
      match = open_match()

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        assert response.data.content =~ "Adding: **10**"
        [row | _] = response.data.components
        assert Enum.at(row.components, 0).custom_id == "bb:#{match.id}:win:add10:10"
        {:ok}
      end)

      click("bb:#{match.id}:win:add10:0", @bettor)
    end

    test "a locked builder is replaced by a locked message" do
      match = open_match()
      {:ok, _} = Betting.lock_match(match, @creator)

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        assert response.data.content =~ "Betting is closed"
        assert response.data.components == []
        {:ok}
      end)

      click("bb:#{match.id}:win:add10:0", @bettor)
    end

    test "Place bet commits the builder total and reports real winnings" do
      match = open_match()
      user_id = to_string(@bettor)

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 7
        assert response.data.content =~ "Bet **100** on **YES** for match ##{match.id}"
        assert response.data.content =~ "currently win **100** coins (stake comes back on top)"
        assert response.data.components == []
        {:ok}
      end)

      click("bb:#{match.id}:win:place:100", @bettor)

      bet = Betting.get_user_bet(match.id, user_id)
      assert bet.side == "win"
      assert bet.amount == 100

      # Starting grant (500) minus the escrowed stake.
      assert Economy.balance(user_id) == 400
    end

    test "an unknown custom id gets an ephemeral error" do
      expect_ephemeral_reply(fn content -> assert content == "Unknown button." end)
      click("bogus:1:2", @bettor)
    end

    test "a forged cross-guild match button is rejected" do
      match = open_match()

      expect_ephemeral_reply(fn content -> assert content =~ "doesn't exist" end)
      click("bet:#{match.id}:win", @bettor, 99)

      assert Betting.get_user_bet(match.id, to_string(@bettor)) == nil
    end
  end

  describe "Call and Raise shortcuts" do
    test "Call reloads totals and opens a trailing-side builder with the exact snapshot" do
      match = open_match()
      {:ok, _} = Betting.place_bet(match, @other, "win", 60)

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.type == 4
        assert response.data.flags == 64
        assert response.data.content =~ "Call snapshot: 60"
        assert response.data.content =~ "Betting on **NO**"

        ids =
          response.data.components
          |> Enum.flat_map(& &1.components)
          |> Enum.map(& &1.custom_id)

        assert "bb:#{match.id}:lose:place:60" in ids
        {:ok}
      end)

      click("counter:#{match.id}:call", @bettor)
      assert Betting.get_user_bet(match.id, to_string(@bettor)) == nil
    end

    test "an unaffordable counter shows the requirement and explicit all-in confirmation" do
      match = open_match()
      {:ok, _} = Betting.place_bet(match, @other, "win", 400)
      Economy.ensure_starting_grant(to_string(@bettor))

      {:ok, _} =
        Economy.debit(to_string(@bettor), 460, "admin_adjust", "counter-test")

      expect(DiscordApiMock, :create_interaction_response, fn _interaction, response ->
        assert response.data.content =~ "requires **400**"
        assert response.data.content =~ "explicitly confirm an all-in counter"
        [row] = response.data.components
        [button] = row.components
        assert button.label == "✅ All-in counter: 40"
        assert button.custom_id == "bb:#{match.id}:lose:place:40"
        {:ok}
      end)

      click("counter:#{match.id}:call", @bettor)
    end

    test "a leading-side bettor cannot use the counter shortcut to switch" do
      match = open_match()
      {:ok, _} = Betting.place_bet(match, @bettor, "win", 60)

      expect_ephemeral_reply(fn content ->
        assert content =~ "already back the leading side"
        assert content =~ "Side-switching"
      end)

      click("counter:#{match.id}:raise", @bettor)
    end
  end

  describe "daily betting notifications" do
    test "notification bell toggles the pre-created role on and off" do
      match = open_match()

      expect(DiscordApiMock, :guild_roles, fn 42 ->
        {:ok, [%{id: 777, name: "bet-notify-today"}]}
      end)

      expect(DiscordApiMock, :add_member_role, fn 42, @bettor, 777 -> {:ok} end)
      expect_ephemeral_reply(fn content -> assert content =~ "Betting alerts are on" end)
      click("betnotify:#{match.id}:toggle", @bettor)

      assert [subscription] = BettingNotifications.list_active("42")
      assert subscription.user_id == to_string(@bettor)

      expect(DiscordApiMock, :guild_roles, fn 42 ->
        {:ok, [%{id: 777, name: "bet-notify-today"}]}
      end)

      expect(DiscordApiMock, :remove_member_role, fn 42, @bettor, 777 -> {:ok} end)
      expect_ephemeral_reply(fn content -> assert content =~ "alerts are muted" end)

      click("betnotify:#{match.id}:toggle", @bettor)
      assert BettingNotifications.list_active("42") == []
    end
  end

  describe "modal submits" do
    test "a valid amount places the bet and escrows the stake" do
      match = open_match()
      user_id = to_string(@bettor)

      expect_ephemeral_reply(fn content ->
        assert content =~ "Bet **100** on **YES** for match ##{match.id}"
        assert content =~ "currently win **100** coins (stake comes back on top)"
        assert content =~ "can grow as coins land on the other side"
      end)

      submit_amount(match, "win", @bettor, "100")

      bet = Betting.get_user_bet(match.id, user_id)
      assert bet.side == "win"
      assert bet.amount == 100
      assert bet.status == "active"

      # Starting grant (500) minus the escrowed stake.
      assert Economy.balance(user_id) == 400
    end

    test "insufficient balance is reported and nothing is written" do
      match = open_match()
      user_id = to_string(@bettor)
      Economy.ensure_starting_grant(user_id)
      {:ok, _} = Economy.debit(user_id, 450, "admin_adjust", "test-drain")

      expect_ephemeral_reply(fn content -> assert content =~ "don't have enough coins" end)

      submit_amount(match, "win", @bettor, "100")

      assert Betting.get_user_bet(match.id, user_id) == nil
      assert Economy.balance(user_id) == 50
    end

    test "a non-numeric amount is rejected before touching the context" do
      match = open_match()

      expect_ephemeral_reply(fn content -> assert content =~ "positive whole number" end)

      submit_amount(match, "win", @bettor, "abc")

      assert Betting.get_user_bet(match.id, to_string(@bettor)) == nil
    end

    test "a locked match rejects the bet" do
      match = open_match()
      {:ok, _} = Betting.lock_match(match, @creator)

      expect_ephemeral_reply(fn content -> assert content =~ "Betting is closed" end)

      submit_amount(match, "win", @bettor, "100")

      assert Betting.get_user_bet(match.id, to_string(@bettor)) == nil
    end

    test "a button for the other side gets an ephemeral error" do
      match = open_match()
      user_id = to_string(@bettor)
      {:ok, _} = Betting.place_bet(match, user_id, "win", 50)

      expect_ephemeral_reply(fn content -> assert content =~ "already bet on the other side" end)

      click("bet:#{match.id}:lose", @bettor)

      assert Betting.get_user_bet(match.id, user_id).amount == 50
    end

    test "a same-side modal submit reports a top-up and accumulated stake" do
      match = open_match()
      {:ok, _} = Betting.place_bet(match, @bettor, "win", 50)

      expect_ephemeral_reply(fn content ->
        assert content =~ "Added **100** on **YES**"
        assert content =~ "stake is now **150**"
      end)

      submit_amount(match, "win", @bettor, "100")
    end

    test "a match id that doesn't exist gets a friendly error" do
      expect_ephemeral_reply(fn content -> assert content =~ "doesn't exist" end)

      interaction =
        modal_interaction("betmodal:999999:win", @bettor, MarketMessage.amount_input_id(), "100")

      Consumer.handle_event({:INTERACTION_CREATE, interaction, nil})
    end
  end

  describe "/bet mine" do
    test "returns the user's active escrow and estimated return" do
      match = open_match()
      {:ok, _} = Betting.place_bet(match, @bettor, "win", 100)

      expect_ephemeral_reply(fn content ->
        assert content =~ "Your active bets"
        assert content =~ "100 escrowed"
        assert content =~ "estimated"
      end)

      BetCommand.execute(%{
        guild_id: 42,
        member: %{user_id: @bettor},
        data: %{options: [%{type: 1, name: "mine", options: []}]}
      })
    end
  end

  describe "/bet faq" do
    test "explains the rules in an ephemeral response" do
      expect_ephemeral_reply(fn content ->
        assert content =~ "Betting FAQ"
        assert content =~ "Pick one side"
        assert content =~ "Call"
        assert content =~ "09:00 UTC"
        assert content =~ "/bet mine"
      end)

      BetCommand.execute(%{
        guild_id: 42,
        member: %{user_id: @bettor},
        data: %{options: [%{type: 1, name: "faq", options: []}]}
      })
    end
  end

  describe "confirm button" do
    test "another bettor confirming a pending resolution pays out winners" do
      match = open_match()
      other_id = to_string(@other)

      {:ok, _} = Betting.place_bet(match, @creator, "win", 100)
      {:ok, _} = Betting.place_bet(match, other_id, "lose", 100)

      # The creator has a stake, so resolution is pending confirmation.
      {:ok, :pending_confirmation, _} =
        Betting.resolve_match(Betting.get_match(match.id), "win", @creator)

      expect_ephemeral_reply(fn content -> assert content =~ "Confirmed" end)

      click("confirm:#{match.id}", @other)

      updated = Betting.get_match(match.id)
      assert updated.state == "resolved"
      assert updated.confirmed_by == other_id

      # Winner: 500 grant - 100 stake + (100 stake returned + 100 winnings).
      assert Economy.balance(@creator) == 600
      # Loser keeps the debit.
      assert Economy.balance(other_id) == 400
    end

    test "the resolver cannot confirm their own resolution" do
      match = open_match()

      {:ok, _} = Betting.place_bet(match, @creator, "win", 100)
      {:ok, _} = Betting.place_bet(match, to_string(@other), "lose", 100)

      {:ok, :pending_confirmation, _} =
        Betting.resolve_match(Betting.get_match(match.id), "win", @creator)

      expect_ephemeral_reply(fn content -> assert content =~ "someone else must confirm" end)

      click("confirm:#{match.id}", String.to_integer(@creator))

      assert Betting.get_match(match.id).state != "resolved"
    end
  end
end
