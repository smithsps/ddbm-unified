defmodule DdbmDiscord.MarketMessageTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting.{Bet, Match, MatchSubject}
  alias DdbmDiscord.Commands.Bet, as: BetCommand
  alias DdbmDiscord.MarketMessage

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

  defp contents(components) do
    Enum.flat_map(components, fn
      %{type: 10, content: content} -> [content]
      %{components: children} when is_list(children) -> contents(children)
      _component -> []
    end)
  end

  defp buttons(components) do
    Enum.flat_map(components, fn
      %{type: 2} = button ->
        [button]

      %{accessory: %{type: 2} = button} = component ->
        [button | buttons(Map.get(component, :components) || [])]

      %{components: children} when is_list(children) ->
        buttons(children)

      _component ->
        []
    end)
  end

  defp put_champion_cache do
    :persistent_term.put({Ddbm.Riot.Champions, :cache}, %{
      mapping: %{64 => %{name: "Lee Sin", slug: "LeeSin"}, 103 => %{name: "Ahri", slug: "Ahri"}},
      version: "14.15.1",
      fetched_at: System.system_time(:second),
      retry_at: 0
    })

    on_exit(fn -> :persistent_term.erase({Ddbm.Riot.Champions, :cache}) end)
  end

  describe "message_options/2" do
    test "returns a Components V2 payload with open-side bet accessories" do
      options =
        MarketMessage.message_options(match(id: 7), "<@&99> A new betting market is open.")

      assert options[:flags] == 32_768
      refute Keyword.has_key?(options, :content)
      refute Keyword.has_key?(options, :embeds)
      assert options[:allowed_mentions] == :roles

      [container] = options[:components]
      assert container.type == 17
      assert container.accent_color == 0x2ECC71
      assert "## 🎲 Test (Custom)" in contents(options[:components])
      assert "-# Market #7" in contents(options[:components])
      assert "-# 🔔 <@&99> A new betting market is open." in contents(options[:components])

      assert Enum.map(buttons(options[:components]), & &1.custom_id) == [
               "bet:7:win",
               "bet:7:lose",
               "betnotify:7:toggle"
             ]
    end

    test "puts a single champion thumbnail on the header section" do
      put_champion_cache()

      options =
        MarketMessage.message_options(
          match(subjects: [%MatchSubject{discord_user_id: "one", champion_id: 64}])
        )

      [container] = options[:components]
      [header | _rest] = container.components

      assert header.accessory == %{
               type: 11,
               media: %{
                 url: "https://ddragon.leagueoflegends.com/cdn/14.15.1/img/champion/LeeSin.png"
               }
             }
    end

    test "keeps custom labels, pool text, and odds byte-for-byte" do
      bets = [
        %Bet{user_id: "alice", side: "win", amount: 100},
        %Bet{user_id: "bob", side: "lose", amount: 200}
      ]

      open_contents =
        contents(
          MarketMessage.message_options(
            match(option_win_label: "Simon", option_lose_label: "Vougz", bets: bets)
          )[:components]
        )

      assert "**Simon · 100 🪙**\nalice · 100" in open_contents
      assert "**Vougz · 200 🪙**\nbob · 200" in open_contents

      assert Enum.map(
               buttons(MarketMessage.message_options(match(bets: bets))[:components]),
               & &1.label
             )
             |> Enum.take(2) == ["Bet WIN · 3×", "Bet LOSE · 1.5×"]

      locked = MarketMessage.message_options(match(state: "locked", bets: bets))
      assert "**WIN · 100 🪙 · pays 3×**\nalice · 100" in contents(locked[:components])
      assert "**LOSE · 200 🪙 · pays 1.5×**\nbob · 200" in contents(locked[:components])
      refute Enum.any?(buttons(locked[:components]), &String.starts_with?(&1.custom_id, "bet:"))
    end

    test "keeps descriptions, status lines, and team ordering" do
      put_champion_cache()

      participants = [
        %{"champion_id" => 64, "team_id" => 100},
        %{"champion_id" => 103, "team_id" => 100},
        %{"champion_id" => 64, "team_id" => 200}
      ]

      options =
        MarketMessage.message_options(
          match(
            auto: true,
            subjects: [%MatchSubject{discord_user_id: "one", champion_id: 64}],
            riot_participants: participants
          )
        )

      [description] =
        Enum.filter(contents(options[:components]), &String.contains?(&1, "**Playing:**"))

      assert description =~ "**Playing:** one"
      assert description =~ "Ahri Lee Sin  vs  ⚔️ Lee Sin"
      assert description =~ "🟢 Betting open — closes"
    end

    test "lays out three or more subjects as a two-column grid" do
      options =
        MarketMessage.message_options(
          match(
            subjects: [
              %MatchSubject{discord_user_id: "alice"},
              %MatchSubject{discord_user_id: "bo"},
              %MatchSubject{discord_user_id: "carol"}
            ]
          )
        )

      [description] =
        Enum.filter(contents(options[:components]), &String.contains?(&1, "**Playing:**"))

      assert description =~ "**Playing:**\nalice    bo\ncarol"
    end

    test "shows payouts and refunds without interactive buttons" do
      resolved =
        MarketMessage.message_options(
          match(
            state: "resolved",
            outcome: "win",
            bets: [
              %Bet{user_id: "alice", side: "win", amount: 100, status: "won", payout: 85},
              %Bet{user_id: "bob", side: "lose", amount: 70, status: "lost"}
            ]
          )
        )

      assert "**Payouts**\n📈 alice +85\n📉 bob −70" in contents(resolved[:components])
      assert buttons(resolved[:components]) == []

      canceled =
        MarketMessage.message_options(
          match(state: "canceled", bets: [%Bet{user_id: "alice", side: "win", amount: 100}])
        )

      assert "**Refunds**\n↩️ alice 100" in contents(canceled[:components])
    end

    test "shows confirm interaction while outcome confirmation is pending" do
      options =
        MarketMessage.message_options(
          match(id: 9, state: "locked", outcome: "win", resolved_by: "creator", confirmed_by: nil)
        )

      assert Enum.map(buttons(options[:components]), & &1.custom_id) == ["confirm:9"]
    end
  end

  describe "counterbet/2" do
    test "offers Call and rounded-up Raise on the trailing side" do
      market =
        match(
          id: 17,
          bets: [
            %Bet{user_id: "alice", side: "win", amount: 61},
            %Bet{user_id: "bob", side: "lose", amount: 20}
          ]
        )

      assert MarketMessage.counterbet(market, :call) == {:ok, "lose", 41}
      assert MarketMessage.counterbet(market, :raise) == {:ok, "lose", 62}

      assert Enum.map(buttons(MarketMessage.message_options(market)[:components]), & &1.label)
             |> Enum.slice(2..-1//1) == ["Even it — 41 on LOSE", "Raise 62", "🔔"]
    end
  end

  describe "amount_modal/4" do
    test "encodes match id and side and carries the amount input" do
      modal = MarketMessage.amount_modal("5", "lose")
      assert modal.data.custom_id == "betmodal:5:lose"
      [row] = modal.data.components
      [input] = row.components
      assert input.custom_id == MarketMessage.amount_input_id()
    end
  end

  describe "Bet.error_message/1" do
    test "maps known reasons to friendly copy and falls back otherwise" do
      assert BetCommand.error_message(:insufficient_balance) =~ "coins"
      assert BetCommand.error_message(:some_unexpected_thing) == "Something went wrong."
    end
  end
end
