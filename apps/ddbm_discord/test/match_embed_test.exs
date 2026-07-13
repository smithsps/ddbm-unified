defmodule DdbmDiscord.MatchEmbedTest do
  use ExUnit.Case, async: true

  alias Ddbm.Betting.Match
  alias DdbmDiscord.MatchEmbed
  alias DdbmDiscord.Commands.Bet

  defp match(attrs) do
    struct(
      %Match{
        id: 1,
        guild_id: "g1",
        title: "Test",
        created_by: "creator",
        state: "open",
        locks_at: DateTime.add(DateTime.utc_now(), 600, :second),
        bets: []
      },
      attrs
    )
  end

  defp custom_ids(components) do
    components
    |> Enum.flat_map(fn row -> row.components end)
    |> Enum.map(& &1.custom_id)
  end

  describe "components/1" do
    test "open match shows WIN and LOSE buttons with side-encoded custom ids" do
      ids = match(id: 7) |> MatchEmbed.components() |> custom_ids()
      assert ids == ["bet:7:win", "bet:7:lose"]
    end

    test "open-but-past-lock match shows no buttons" do
      m = match(id: 7, locks_at: DateTime.add(DateTime.utc_now(), -60, :second))
      assert MatchEmbed.components(m) == []
    end

    test "pending-confirmation match shows a confirm button" do
      m =
        match(
          id: 9,
          state: "locked",
          outcome: "win",
          resolved_by: "creator",
          confirmed_by: nil
        )

      assert custom_ids(MatchEmbed.components(m)) == ["confirm:9"]
    end

    test "plain locked (not pending) and resolved matches show no buttons" do
      assert MatchEmbed.components(match(id: 1, state: "locked")) == []
      assert MatchEmbed.components(match(id: 1, state: "resolved", outcome: "win")) == []
      assert MatchEmbed.components(match(id: 1, state: "canceled")) == []
    end
  end

  describe "amount_modal/2" do
    test "encodes match id and side and carries the amount input" do
      modal = MatchEmbed.amount_modal("5", "lose")
      assert modal.type == 9
      assert modal.data.custom_id == "betmodal:5:lose"

      [row] = modal.data.components
      [input] = row.components
      assert input.custom_id == MatchEmbed.amount_input_id()
    end
  end

  describe "Bet.error_message/1" do
    test "maps known reasons to friendly copy and falls back otherwise" do
      assert Bet.error_message(:insufficient_balance) =~ "coins"
      assert Bet.error_message(:already_bet) =~ "already"
      assert Bet.error_message(:cannot_self_confirm) =~ "confirm"
      assert Bet.error_message(:some_unexpected_thing) == "Something went wrong."
    end
  end
end
