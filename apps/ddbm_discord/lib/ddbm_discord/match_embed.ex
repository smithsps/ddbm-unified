defmodule DdbmDiscord.MatchEmbed do
  @moduledoc """
  Builds the live match embed and its interactive components from a
  `Ddbm.Betting.Match` (with its bets preloaded).

  Custom ids encode only the match id and side (never user identity, which is
  read from the interaction):

    - `bet:<match_id>:win` / `bet:<match_id>:lose` — open the amount modal
    - `betmodal:<match_id>:<side>` — the modal's own id
    - `confirm:<match_id>` — confirm a pending resolution
  """

  alias Ddbm.Betting
  alias Ddbm.Betting.Match
  alias Ddbm.Discord
  alias Ddbm.Riot.Champions
  alias DdbmDiscord.ChampionEmojis
  alias Nostrum.Struct.Component.{ActionRow, Button, TextInput}
  alias Nostrum.Constants.{ButtonStyle, TextInputStyle}

  @green 0x2ECC71
  @yellow 0xF1C40F
  @blurple 0x5865F2
  @red 0xE74C3C
  @max_visible_bettors 12

  @amount_input_id "amount"

  def amount_input_id, do: @amount_input_id

  @doc "Builds the embed map for a match."
  def embed(%Match{} = match) do
    bets = match.bets || []
    {win_bets, lose_bets} = Enum.split_with(bets, &(&1.side == "win"))
    thumbnail = thumbnail_for(match)

    embed = %{
      title: title_for(match),
      description: description_for(match),
      color: color_for(match),
      fields: [
        %{name: "Market status", value: status_line(match), inline: false},
        side_field("win", win_bets, match),
        side_field("lose", lose_bets, match)
      ],
      footer: %{text: footer_text(match)}
    }

    if thumbnail, do: Map.put(embed, :thumbnail, %{url: thumbnail}), else: embed
  end

  @doc "Builds the component action rows (buttons) for a match's current state."
  def components(%Match{state: "open"} = match) do
    if Betting.locked?(match) do
      # locks_at passed but state not yet flipped: betting is closed.
      []
    else
      [
        ActionRow.action_row([
          Button.interaction_button(
            "✅ Bet #{Betting.side_label(match, "win")}",
            "bet:#{match.id}:win",
            style: ButtonStyle.success()
          ),
          Button.interaction_button(
            "❌ Bet #{Betting.side_label(match, "lose")}",
            "bet:#{match.id}:lose",
            style: ButtonStyle.danger()
          )
        ])
      ]
    end
  end

  def components(%Match{} = match) do
    if Betting.pending_confirmation?(match) do
      [
        ActionRow.action_row([
          Button.interaction_button("Confirm outcome", "confirm:#{match.id}",
            style: ButtonStyle.primary()
          )
        ])
      ]
    else
      []
    end
  end

  @doc "Builds the modal shown after a Bet WIN/LOSE button click."
  def amount_modal(match_or_id, side, balance \\ nil, context \\ nil)

  def amount_modal(%Match{} = match, side, balance, existing_bet) do
    side_label = Betting.side_label(match, side)
    title = truncate_modal_title("#{side_label} • #{match.title}")

    placeholder =
      case existing_bet do
        nil ->
          "Balance: #{balance} • e.g. 100"

        bet ->
          "Adds to your #{bet.amount} on #{Betting.side_label(match, bet.side)} • Balance: #{balance}"
      end

    amount_modal_data(match.id, side, title, "Coins on #{side_label}", placeholder)
  end

  def amount_modal(match_id, side, balance, label) do
    label = label || if(side == "win", do: "WIN", else: "LOSE")
    placeholder = if is_integer(balance), do: "Balance: #{balance} • e.g. 100", else: "e.g. 100"

    amount_modal_data(
      match_id,
      side,
      "#{label} • Match ##{match_id}",
      "Coins on #{label}",
      placeholder
    )
  end

  defp amount_modal_data(match_id, side, title, label, placeholder) do
    title = truncate_modal_title(title)
    label = String.slice(label, 0, 45)
    placeholder = String.slice(placeholder, 0, 100)

    %{
      type: 9,
      data: %{
        custom_id: "betmodal:#{match_id}:#{side}",
        title: title,
        components: [
          ActionRow.action_row(
            TextInput.text_input(label, @amount_input_id,
              style: TextInputStyle.short(),
              placeholder: placeholder,
              required: true
            )
          )
        ]
      }
    }
  end

  defp truncate_modal_title(title) do
    if String.length(title) <= 45, do: title, else: String.slice(title, 0, 42) <> "…"
  end

  ## Internal

  defp title_for(%Match{title: title}), do: "🎲 #{title}"

  defp description_for(%Match{} = match) do
    source_line =
      if match.auto do
        "🎮 **League of Legends • Riot tracked**"
      else
        "✍️ **Opened by:** #{display_name(match.created_by, match.guild_id)}"
      end

    subject_lines = subject_lines(match)

    subject_line =
      case subject_lines do
        [] ->
          ""

        [subject] ->
          "👤 **Playing:** #{subject}\n"

        subjects ->
          "👥 **Playing:** #{Enum.join(subjects, " & ")}\n"
      end

    instruction =
      if match.auto,
        do: "Riot settles the result automatically.",
        else: "Choose a side below; your stake is held until settlement."

    "#{source_line}\n#{subject_line}#{team_lines(match)}#{game_time_line(match)}#{streak_line(match)}#{instruction}"
  end

  defp streak_line(%Match{streak_outcome: o, streak_count: c, streak_multiplier_bps: bps} = match)
       when o in ["win", "lose"] and bps > 1000 do
    subject = display_name(match.subject_discord_id, match.guild_id)

    "🔥 **#{subject} is on a #{c}-game #{streak_word(o)} streak** — betting #{Betting.side_label(match, opposite_side(o))} pays **#{multiplier_label(bps)}×**\n"
  end

  defp streak_line(%Match{}), do: ""
  defp streak_word("lose"), do: "loss"
  defp streak_word("win"), do: "win"
  defp opposite_side("lose"), do: "win"
  defp opposite_side("win"), do: "lose"

  defp multiplier_label(bps) do
    whole = div(bps, 1000)
    frac = rem(bps, 1000)

    if frac == 0 do
      "#{whole}"
    else
      fraction =
        frac |> Integer.to_string() |> String.pad_leading(3, "0") |> String.trim_trailing("0")

      "#{whole}.#{fraction}"
    end
  end

  defp team_lines(%Match{riot_participants: participants} = match)
       when is_list(participants) and participants != [] do
    ally_team = ally_team_id(match)

    {allies, enemies} =
      Enum.split_with(participants, &(participant_value(&1, :team_id) == ally_team))

    "🤝 **Allies:** #{champion_entries(allies)}\n⚔️ **Enemies:** #{champion_entries(enemies)}\n"
  end

  defp team_lines(%Match{}), do: ""

  defp ally_team_id(%Match{subjects: subjects}) when is_list(subjects) do
    Enum.find_value(subjects, 100, & &1.team_id)
  end

  defp ally_team_id(%Match{}), do: 100

  defp champion_entries(participants) do
    participants
    |> Enum.map(&participant_value(&1, :champion_id))
    |> Enum.reject(&is_nil/1)
    |> Enum.map(&(ChampionEmojis.mention(&1) || Champions.display_name(&1)))
    |> Enum.join(" ")
  end

  # Participant maps are string-keyed after a DB round-trip but may be
  # atom-keyed on a freshly built struct.
  defp participant_value(map, key), do: Map.get(map, Atom.to_string(key)) || Map.get(map, key)

  defp subject_lines(%Match{subjects: subjects} = match)
       when is_list(subjects) and subjects != [] do
    Enum.map(subjects, fn subject ->
      name = display_name(subject.discord_user_id, match.guild_id)

      case Champions.icon_url(subject.champion_id) do
        nil -> name
        _icon -> "#{name} — **#{Champions.display_name(subject.champion_id)}**"
      end
    end)
  end

  defp subject_lines(%Match{} = match) do
    Betting.subject_discord_ids(match)
    |> Enum.map(&display_name(&1, match.guild_id))
  end

  defp thumbnail_for(%Match{subjects: [subject]}) do
    Champions.icon_url(subject.champion_id)
  end

  defp thumbnail_for(%Match{}), do: nil

  defp game_time_line(%Match{auto: true, game_started_at: started, game_ended_at: ended})
       when not is_nil(started) and not is_nil(ended) do
    seconds = max(DateTime.diff(ended, started, :second), 0)
    "⏱️ Game length: #{div(seconds, 60)}m\n"
  end

  defp game_time_line(%Match{auto: true, game_started_at: started, game_ended_at: nil})
       when not is_nil(started) do
    "⏱️ In game since <t:#{unix(started)}:R>\n"
  end

  defp game_time_line(%Match{}), do: ""

  defp status_line(%Match{state: "open"} = match) do
    cond do
      Betting.locked?(match) ->
        "🔒 **BETTING CLOSED**\nThe deadline has passed."

      match.auto_status == "searching" ->
        "🟢 **BETTING OPEN**\nCloses <t:#{unix(match.locks_at)}:R> • <t:#{unix(match.locks_at)}:t>"

      true ->
        "🟢 **BETTING OPEN**\nCloses <t:#{unix(match.locks_at)}:R> • <t:#{unix(match.locks_at)}:t>"
    end
  end

  defp status_line(%Match{state: "locked"} = match) do
    cond do
      Betting.pending_confirmation?(match) ->
        "🟡 **#{Betting.side_label(match, match.outcome)}** reported • awaiting confirmation"

      match.auto_status == "awaiting_result" ->
        "⏳ **GAME ENDED** • awaiting Riot result"

      match.auto_status == "searching" ->
        "🔎 **BETTING LOCKED** • watching match history"

      match.auto_status == "abandoned" ->
        "⚠️ **RESULT DELAYED** • admin action required"

      true ->
        "🔒 **BETTING LOCKED** • no more bets"
    end
  end

  defp status_line(%Match{state: "resolved", outcome: outcome} = match),
    do: "🏁 **RESOLVED • #{Betting.side_label(match, outcome)}**"

  defp status_line(%Match{state: "canceled"}), do: "🚫 **CANCELED** • all bets refunded"

  defp color_for(%Match{state: "open"} = match) do
    if Betting.locked?(match), do: @yellow, else: @green
  end

  defp color_for(%Match{state: "locked"}), do: @yellow
  defp color_for(%Match{state: "resolved"}), do: @blurple
  defp color_for(%Match{state: "canceled"}), do: @red

  defp side_field(side, bets, match) do
    total = bets |> Enum.map(& &1.amount) |> Enum.sum()
    count = length(bets)
    label = side_label(side, match)

    value =
      cond do
        bets == [] and betting_open?(match) -> "_Be the first on this side_"
        bets == [] -> "_No bets_"
        betting_open?(match) -> "_Bettors revealed at lock_"
        true -> bettor_lines(bets, count, match)
      end

    %{name: "#{label} • #{total} 🪙 • #{bet_count(count)}", value: value, inline: true}
  end

  defp betting_open?(%Match{state: "open"} = match), do: not Betting.locked?(match)
  defp betting_open?(%Match{}), do: false

  defp bettor_lines(bets, count, match) do
    bets
    |> Enum.sort_by(& &1.amount, :desc)
    |> Enum.take(@max_visible_bettors)
    |> Enum.map(fn bet ->
      "• #{display_name(bet.user_id, match.guild_id)} — **#{bet.amount}**"
    end)
    |> append_hidden_count(count)
    |> Enum.join("\n")
  end

  defp side_label(side, %{state: "resolved", outcome: side} = match),
    do: "🏆 #{Betting.side_label(match, side)} • WINNER"

  defp side_label("win", match), do: "✅ #{Betting.side_label(match, "win")}"
  defp side_label("lose", match), do: "❌ #{Betting.side_label(match, "lose")}"

  defp append_hidden_count(lines, count) when count > @max_visible_bettors,
    do: lines ++ ["_…and #{count - @max_visible_bettors} more_"]

  defp append_hidden_count(lines, _count), do: lines

  defp bet_count(1), do: "1 bet"
  defp bet_count(count), do: "#{count} bets"

  defp footer_text(%Match{} = match) do
    "Market ##{match.id} • One side per person • top up any time before lock • House matches up to #{Ddbm.Economy.Config.house_match_per_person()} • Win up to #{Ddbm.Economy.Config.max_payout_multiple()}× from the other side"
  end

  defp display_name(discord_id, guild_id) do
    Discord.get_display_name(discord_id, guild_id) || "<@#{discord_id}>"
  end

  defp unix(%DateTime{} = dt), do: DateTime.to_unix(dt)
end
