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

  defp put_champion_emoji_cache do
    previous_app_id = Application.get_env(:ddbm_discord, :app_id)
    previous_config = Application.get_env(:ddbm_discord, DdbmDiscord.ChampionEmojis)
    Application.put_env(:ddbm_discord, :app_id, 999)
    Application.put_env(:ddbm_discord, DdbmDiscord.ChampionEmojis, enabled: true)

    :persistent_term.put({DdbmDiscord.ChampionEmojis, :cache}, %{
      app_id: 999,
      emojis: %{"LeeSin" => 555},
      loaded: true,
      retry_at: 0,
      champion_retry_at: %{}
    })

    on_exit(fn ->
      :persistent_term.erase({DdbmDiscord.ChampionEmojis, :cache})

      if previous_app_id do
        Application.put_env(:ddbm_discord, :app_id, previous_app_id)
      else
        Application.delete_env(:ddbm_discord, :app_id)
      end

      if previous_config do
        Application.put_env(:ddbm_discord, DdbmDiscord.ChampionEmojis, previous_config)
      else
        Application.delete_env(:ddbm_discord, DdbmDiscord.ChampionEmojis)
      end
    end)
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
      assert ids == ["bet:7:win", "bet:7:lose", "betnotify:7:toggle"]
      assert List.last(List.last(components).components).label == "🔔"
      assert Enum.map(hd(components).components, & &1.label) == ["Bet WIN", "Bet LOSE"]
    end

    test "custom labels appear on buttons and fields" do
      m = match(option_win_label: "Simon", option_lose_label: "Vougz")

      assert Enum.map(hd(MatchEmbed.components(m)).components, & &1.label) == [
               "Bet Simon",
               "Bet Vougz"
             ]

      [win, lose] = MatchEmbed.embed(m).fields
      assert win.name =~ "Simon · 0 🪙"
      assert lose.name =~ "Vougz · 0 🪙"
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
      assert description =~ "**Playing:**"
      assert description =~ "one & two"
    end

    test "does not repeat champion names when an inline emoji is unavailable" do
      put_champion_cache()

      m =
        match(
          subjects: [
            %MatchSubject{discord_user_id: "one", champion_id: 64},
            %MatchSubject{discord_user_id: "two", champion_id: 64}
          ]
        )

      assert MatchEmbed.embed(m).description =~ "**Playing:** one & two"
      refute MatchEmbed.embed(m).description =~ "one — **Lee Sin**"
    end

    test "places the champion icon before the player name" do
      put_champion_cache()
      put_champion_emoji_cache()

      m = match(auto: true, subjects: [%MatchSubject{discord_user_id: "one", champion_id: 64}])
      description = MatchEmbed.embed(m).description

      assert description =~ "**Playing:** <:LeeSin:555> one"
      refute description =~ "League of Legends • Riot tracked"
      refute description =~ "Riot settles the result automatically"
    end

    test "orders each team's champions by display name" do
      put_champion_cache()

      participants = [
        %{"champion_id" => 64, "team_id" => 100},
        %{"champion_id" => 103, "team_id" => 100},
        %{"champion_id" => 64, "team_id" => 200},
        %{"champion_id" => 103, "team_id" => 200}
      ]

      m =
        match(
          subjects: [%MatchSubject{discord_user_id: "one", champion_id: 64, team_id: 100}],
          riot_participants: participants
        )

      description = MatchEmbed.embed(m).description
      assert description =~ "Ahri Lee Sin  vs  ⚔️ Ahri Lee Sin"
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
      assert description =~ "Ahri Ahri Ahri Ahri Ahri  vs  ⚔️ Lee Sin Lee Sin Lee Sin Lee Sin Lee Sin"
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

    test "puts status in the description and summarizes both pools" do
      m =
        match(
          bets: [
            %BetRecord{user_id: "alice", side: "win", amount: 125},
            %BetRecord{user_id: "bob", side: "lose", amount: 75}
          ]
        )

      embed = MatchEmbed.embed(m)
      [win, lose] = embed.fields

      refute Enum.any?(embed.fields, &(&1.name == "Status"))
      assert embed.description =~ "🟢 Betting open — closes"
      assert win.name == "WIN · 125 🪙"
      assert lose.name == "LOSE · 75 🪙"
      assert embed.footer.text == "Market #1"
    end

    test "shows bettor names and accumulated amounts while betting is open" do
      bets = [%BetRecord{user_id: "alice", side: "win", amount: 125}]

      [open_win, _lose] = MatchEmbed.embed(match(bets: bets)).fields
      assert open_win.value =~ "alice · 125"

      [locked_win, locked_lose] =
        MatchEmbed.embed(match(state: "locked", bets: bets)).fields

      assert locked_win.value =~ "alice · 125"
      assert locked_lose.value =~ "No bets"
    end

    test "offers Call and rounded-up Raise on the trailing side" do
      m =
        match(
          id: 17,
          bets: [
            %BetRecord{user_id: "alice", side: "win", amount: 61},
            %BetRecord{user_id: "bob", side: "lose", amount: 20}
          ]
        )

      assert MatchEmbed.counterbet(m, :call) == {:ok, "lose", 41}
      assert MatchEmbed.counterbet(m, :raise) == {:ok, "lose", 62}

      ids = custom_ids(MatchEmbed.components(m))
      assert "counter:17:call" in ids
      assert "counter:17:raise" in ids

      labels = Enum.map(List.last(MatchEmbed.components(m)).components, & &1.label)
      assert "Even it — 41 on LOSE" in labels
      assert "Raise 62" in labels
    end

    test "shows stored net payouts after resolution" do
      m =
        match(
          state: "resolved",
          outcome: "win",
          bets: [
            %BetRecord{user_id: "alice", side: "win", amount: 100, status: "won", payout: 85},
            %BetRecord{user_id: "bob", side: "lose", amount: 70, status: "lost", payout: 0}
          ]
        )

      [payouts] = MatchEmbed.embed(m).fields
      assert payouts.name == "Payouts"
      assert payouts.value =~ "📈 alice +85"
      assert payouts.value =~ "📉 bob −70"
      assert MatchEmbed.embed(m).description =~ "🏁 WIN takes it — 70 🪙 pool"
    end

    test "summarizes bettors beyond the Discord-friendly display limit" do
      bets =
        Enum.map(1..14, fn id ->
          %BetRecord{user_id: "bettor-#{id}", side: "win", amount: id}
        end)

      [win, _lose] = MatchEmbed.embed(match(state: "locked", bets: bets)).fields
      assert win.value =~ "…and 2 more"
    end

    test "brands league titles and labels custom titles" do
      assert MatchEmbed.embed(match(type: "league", title: "Will voug win? (League)")).title ==
               "🎲 Will voug win?"

      assert MatchEmbed.embed(match(title: "A prop")).title == "🎲 A prop (Custom)"
    end

    test "adds implied odds to bet buttons and locked side fields" do
      bets = [
        %BetRecord{user_id: "alice", side: "win", amount: 100},
        %BetRecord{user_id: "bob", side: "lose", amount: 200}
      ]

      labels = Enum.map(hd(MatchEmbed.components(match(bets: bets))).components, & &1.label)
      assert labels == ["Bet WIN · 3×", "Bet LOSE · 1.5×"]

      [win, lose] = MatchEmbed.embed(match(state: "locked", bets: bets)).fields
      assert win.name == "WIN · 100 🪙 · pays 3×"
      assert lose.name == "LOSE · 200 🪙 · pays 1.5×"
    end

    test "shows canceled refunds in one field" do
      [refunds] =
        MatchEmbed.embed(
          match(state: "canceled", bets: [%BetRecord{user_id: "alice", side: "win", amount: 100}])
        ).fields

      assert refunds == %{name: "Refunds", value: "↩️ alice 100", inline: false}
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
