defmodule DdbmDiscord.MatchEmbedTest do
  use Ddbm.DataCase, async: false

  alias Ddbm.Betting.{Match, MatchSubject}
  alias Ddbm.Betting.Bet, as: BetRecord
  alias DdbmDiscord.MatchEmbed
  alias DdbmDiscord.Commands.Bet

  defp put_champion_cache do
    :persistent_term.put({Ddbm.Riot.Champions, :cache}, %{
      mapping: %{64 => %{name: "Lee Sin", slug: "LeeSin"}, 103 => %{name: "Ahri", slug: "Ahri"}},
      version: "14.15.1",
      fetched_at: System.system_time(:second),
      retry_at: 0
    })

    on_exit(fn -> :persistent_term.erase({Ddbm.Riot.Champions, :cache}) end)
  end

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
      components = MatchEmbed.components(match(id: 7))
      ids = custom_ids(components)
      assert ids == ["bet:7:win", "bet:7:lose"]
      assert Enum.map(hd(components).components, & &1.label) == ["✅ Bet WIN", "❌ Bet LOSE"]
    end

    test "custom labels appear on buttons and fields" do
      m = match(option_win_label: "Simon", option_lose_label: "Vougz")

      assert Enum.map(hd(MatchEmbed.components(m)).components, & &1.label) == [
               "✅ Bet Simon",
               "❌ Bet Vougz"
             ]

      [_status, win, lose] = MatchEmbed.embed(m).fields
      assert win.name =~ "✅ Simon"
      assert lose.name =~ "❌ Vougz"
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

  describe "embed/1" do
    test "lists every represented teammate" do
      m =
        match(
          title: "Will One & Two win? (League)",
          subjects: [
            %MatchSubject{discord_user_id: "one", display_name: "One"},
            %MatchSubject{discord_user_id: "two", display_name: "Two"}
          ]
        )

      description = MatchEmbed.embed(m).description
      assert description =~ "👥 **Playing:**"
      assert description =~ "one & two"
    end

    test "shows known champion names for loaded subjects" do
      put_champion_cache()

      m =
        match(
          subjects: [
            %MatchSubject{discord_user_id: "one", champion_id: 64},
            %MatchSubject{discord_user_id: "two", champion_id: 64}
          ]
        )

      assert MatchEmbed.embed(m).description =~
               "👥 **Playing:** one — **Lee Sin** & two — **Lee Sin**"
    end

    test "lists both full teams when riot_participants are present" do
      put_champion_cache()

      participants =
        for i <- 1..10 do
          if i <= 5,
            do: %{"champion_id" => 64, "team_id" => 100},
            else: %{"champion_id" => 103, "team_id" => 200}
        end

      m =
        match(
          subjects: [%MatchSubject{discord_user_id: "one", champion_id: 103, team_id: 200}],
          riot_participants: participants
        )

      description = MatchEmbed.embed(m).description
      # Emojis are disabled in test, so entries fall back to champion names;
      # the subject sits on team 200, so Ahri's team is the allied side.
      assert description =~ "🤝 **Allies:** Ahri Ahri Ahri Ahri Ahri"
      assert description =~ "⚔️ **Enemies:** Lee Sin Lee Sin Lee Sin Lee Sin Lee Sin"
    end

    test "shows no team lines without riot_participants" do
      description = MatchEmbed.embed(match(id: 2)).description
      refute description =~ "Allies"
      refute description =~ "Enemies"
    end

    test "adds a thumbnail for a single known champion subject" do
      put_champion_cache()

      m = match(subjects: [%MatchSubject{discord_user_id: "one", champion_id: 64}])
      embed = MatchEmbed.embed(m)

      assert embed.thumbnail == %{
               url: "https://ddragon.leagueoflegends.com/cdn/14.15.1/img/champion/LeeSin.png"
             }
    end

    test "shows relative time while playing and final duration after the game" do
      started = DateTime.add(DateTime.utc_now(), -600, :second) |> DateTime.truncate(:second)

      in_game = MatchEmbed.embed(match(auto: true, game_started_at: started))
      assert in_game.description =~ "⏱️ In game since <t:#{DateTime.to_unix(started)}:R>"

      ended = DateTime.add(started, 1_860, :second)

      finished =
        MatchEmbed.embed(match(auto: true, game_started_at: started, game_ended_at: ended))

      assert finished.description =~ "⏱️ Game length: 31m"

      refute MatchEmbed.embed(match(auto: true)).description =~ "⏱️"
      refute MatchEmbed.embed(match(game_started_at: started)).description =~ "⏱️"
    end

    test "leads with status and summarizes both pools" do
      m =
        match(
          bets: [
            %BetRecord{user_id: "alice", side: "win", amount: 125},
            %BetRecord{user_id: "bob", side: "lose", amount: 75}
          ]
        )

      embed = MatchEmbed.embed(m)
      [status, win, lose] = embed.fields

      assert status.name == "Market status"
      assert status.value =~ "BETTING OPEN"
      assert win.name =~ "✅ WIN • 125 🪙 • 1 bet"
      assert lose.name =~ "❌ LOSE • 75 🪙 • 1 bet"
      assert embed.footer.text =~ "House matches up to 100"
      assert embed.footer.text =~ "Win up to 5× from the other side"
      refute embed.footer.text =~ "pool"
    end

    test "hides bettor names while betting is open, reveals them at lock" do
      bets = [%BetRecord{user_id: "alice", side: "win", amount: 125}]

      [_status, open_win, _lose] = MatchEmbed.embed(match(bets: bets)).fields
      assert open_win.value =~ "revealed at lock"
      refute open_win.value =~ "alice"

      [_status, locked_win, locked_lose] =
        MatchEmbed.embed(match(state: "locked", bets: bets)).fields

      assert locked_win.value =~ "alice — **125**"
      assert locked_lose.value =~ "No bets"
    end

    test "marks the winning pool after resolution" do
      m =
        match(
          state: "resolved",
          outcome: "win",
          bets: [%BetRecord{user_id: "alice", side: "win", amount: 100}]
        )

      [_status, win, _lose] = MatchEmbed.embed(m).fields
      assert win.name =~ "🏆 WIN • WINNER"
    end

    test "summarizes bettors beyond the Discord-friendly display limit" do
      bets =
        Enum.map(1..14, fn id ->
          %BetRecord{user_id: "bettor-#{id}", side: "win", amount: id}
        end)

      [_status, win, _lose] = MatchEmbed.embed(match(state: "locked", bets: bets)).fields
      assert win.value =~ "…and 2 more"
    end
  end

  describe "amount_modal/4" do
    test "encodes match id and side and carries the amount input" do
      modal = MatchEmbed.amount_modal("5", "lose")
      assert modal.type == 9
      assert modal.data.custom_id == "betmodal:5:lose"

      [row] = modal.data.components
      [input] = row.components
      assert input.custom_id == MatchEmbed.amount_input_id()
    end

    test "uses the match title and fresh-bet balance placeholder" do
      modal = MatchEmbed.amount_modal(match(title: "Simon's ranked game"), "win", 320, nil)
      [row] = modal.data.components
      [input] = row.components
      assert modal.data.title == "WIN • Simon's ranked game"
      assert input.label == "Coins on WIN"
      assert input.placeholder == "Balance: 320 • e.g. 100"
    end

    test "describes an existing stake and truncates long modal titles" do
      m = match(title: String.duplicate("A", 60))
      existing = %BetRecord{amount: 150, side: "lose"}
      modal = MatchEmbed.amount_modal(m, "lose", 320, existing)
      [row] = modal.data.components
      [input] = row.components
      assert String.length(modal.data.title) <= 45
      assert modal.data.title =~ "LOSE •"
      assert input.label == "Coins on LOSE"
      assert input.placeholder == "Adds to your 150 on LOSE • Balance: 320"
    end
  end

  describe "Bet.error_message/1" do
    test "maps known reasons to friendly copy and falls back otherwise" do
      assert Bet.error_message(:insufficient_balance) =~ "coins"
      assert Bet.error_message(:already_bet) =~ "already"
      assert Bet.error_message(:other_side) =~ "other side"
      assert Bet.error_message(:cannot_self_confirm) =~ "confirm"
      assert Bet.error_message(:some_unexpected_thing) == "Something went wrong."
    end
  end
end
