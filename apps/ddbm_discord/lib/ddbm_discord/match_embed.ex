defmodule DdbmDiscord.MatchEmbed do
  @moduledoc """
  Builds the live match embed and its interactive components from a
  `Ddbm.Betting.Match` (with its bets preloaded).

  Custom ids encode only the match id and side (never user identity, which is
  read from the interaction):

    - `bet:<match_id>:win` / `bet:<match_id>:lose` — open the amount modal
    - `betmodal:<match_id>:<side>` — the modal's own id
    - `counter:<match_id>:call|raise` — open a snapshot counterbet builder
    - `betnotify:<match_id>:toggle` — toggle today's alert role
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
      fields: fields_for(match, win_bets, lose_bets),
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
      bet_row =
        ActionRow.action_row([
          Button.interaction_button(
            bet_button_label(match, "win"),
            "bet:#{match.id}:win",
            style: ButtonStyle.success()
          ),
          Button.interaction_button(
            bet_button_label(match, "lose"),
            "bet:#{match.id}:lose",
            style: ButtonStyle.danger()
          )
        ])

      shortcut_buttons =
        case counterbet(match, :call) do
          {:ok, side, call_amount} ->
            {:ok, ^side, raise_amount} = counterbet(match, :raise)
            side_label = Betting.side_label(match, side)

            [
              Button.interaction_button(
                "Even it — #{call_amount} on #{side_label}",
                "counter:#{match.id}:call",
                style: side_button_style(side)
              ),
              Button.interaction_button(
                "Raise #{raise_amount}",
                "counter:#{match.id}:raise",
                style: ButtonStyle.primary()
              )
            ]

          :balanced ->
            []
        end

      alert_buttons = [
        Button.interaction_button("🔔", "betnotify:#{match.id}:toggle",
          style: ButtonStyle.secondary()
        )
      ]

      [bet_row, ActionRow.action_row(shortcut_buttons ++ alert_buttons)]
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

  @doc "Returns the current trailing side and the requested counterbet amount."
  def counterbet(%Match{} = match, kind) when kind in [:call, :raise] do
    totals =
      Enum.reduce(match.bets || [], %{"win" => 0, "lose" => 0}, fn bet, acc ->
        Map.update!(acc, bet.side, &(&1 + bet.amount))
      end)

    case totals do
      %{"win" => total, "lose" => total} ->
        :balanced

      %{"win" => win, "lose" => lose} ->
        {side, difference} = if win < lose, do: {"win", lose - win}, else: {"lose", win - lose}
        amount = if kind == :raise, do: div(difference * 3 + 1, 2), else: difference
        {:ok, side, amount}
    end
  end

  defp side_button_style("win"), do: ButtonStyle.success()
  defp side_button_style("lose"), do: ButtonStyle.danger()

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

  defp title_for(%Match{type: "league", title: title}) do
    "#{ChampionEmojis.league_logo() || "🎲"} #{String.replace_suffix(title, " (League)", "")}"
  end

  defp title_for(%Match{title: title}), do: "🎲 #{title} (Custom)"

  defp description_for(%Match{} = match) do
    source_line =
      if match.auto, do: "", else: "✍️ **Opened by:** #{display_name(match.created_by, match.guild_id)}"

    subject_lines = subject_lines(match)

    subject_line =
      case subject_lines do
        [] ->
          ""

        [subject] ->
          "**Playing:** #{subject}"

        subjects ->
          "**Playing:** #{Enum.join(subjects, " & ")}"
      end

    instruction =
      if match.auto,
        do: "",
        else: "Choose a side below; your stake is held until settlement."

    [source_line, subject_line, team_lines(match), game_time_line(match), streak_line(match), instruction,
     status_line(match)]
    |> Enum.reject(&(&1 == ""))
    |> Enum.join("\n")
  end

  defp streak_line(%Match{streak_outcome: o, streak_count: c, streak_multiplier_bps: bps} = match)
       when o in ["win", "lose"] and bps > 1000 do
    subject = display_name(match.subject_discord_id, match.guild_id)

    "🔥 **#{subject} is on a #{c}-game #{streak_word(o)} streak** — betting #{Betting.side_label(match, opposite_side(o))} pays **#{multiplier_label(bps)}×**"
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

    "#{champion_entries(allies)}  vs  ⚔️ #{champion_entries(enemies)}"
  end

  defp team_lines(%Match{}), do: ""

  defp ally_team_id(%Match{subjects: subjects}) when is_list(subjects) do
    Enum.find_value(subjects, 100, & &1.team_id)
  end

  defp ally_team_id(%Match{}), do: 100

  defp champion_entries(participants) do
    participants
    |> Enum.sort_by(fn participant ->
      champion_id = participant_value(participant, :champion_id)
      {Champions.display_name(champion_id), champion_id}
    end)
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

      case ChampionEmojis.mention(subject.champion_id) do
        nil -> name
        icon -> "#{icon} #{name}"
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
    "⏱️ Game length: #{div(seconds, 60)}m"
  end

  defp game_time_line(%Match{auto: true, game_started_at: started, game_ended_at: nil})
       when not is_nil(started) do
    "⏱️ In game since <t:#{unix(started)}:R>"
  end

  defp game_time_line(%Match{}), do: ""

  defp status_line(%Match{state: "open"} = match) do
    cond do
      Betting.locked?(match) ->
        "🔒 **BETTING CLOSED** • The deadline has passed."

      match.auto_status == "searching" ->
        "🟢 Betting open — closes <t:#{unix(match.locks_at)}:R> · <t:#{unix(match.locks_at)}:t>"

      true ->
        "🟢 Betting open — closes <t:#{unix(match.locks_at)}:R> · <t:#{unix(match.locks_at)}:t>"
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

  defp status_line(%Match{state: "resolved", outcome: outcome} = match) do
    losing_stakes =
      (match.bets || [])
      |> Enum.reject(&(&1.side == outcome))
      |> Enum.sum_by(& &1.amount)

    base = "🏁 #{Betting.side_label(match, outcome)} takes it"
    if losing_stakes == 0, do: base, else: "#{base} — #{losing_stakes} 🪙 pool"
  end

  defp status_line(%Match{state: "canceled"}), do: "🚫 Canceled — all bets refunded"

  defp color_for(%Match{state: "open"} = match) do
    if Betting.locked?(match), do: @yellow, else: @green
  end

  defp color_for(%Match{state: "locked"}), do: @yellow
  defp color_for(%Match{state: "resolved"}), do: @blurple
  defp color_for(%Match{state: "canceled"}), do: @red

  defp fields_for(%Match{state: "resolved"} = match, _win_bets, _lose_bets),
    do: [%{name: "Payouts", value: payout_lines(match), inline: false}]

  defp fields_for(%Match{state: "canceled"} = match, _win_bets, _lose_bets),
    do: [%{name: "Refunds", value: refund_lines(match), inline: false}]

  defp fields_for(match, win_bets, lose_bets),
    do: [side_field("win", win_bets, match), side_field("lose", lose_bets, match)]

  defp side_field(side, bets, match) do
    total = bets |> Enum.map(& &1.amount) |> Enum.sum()
    count = length(bets)

    value =
      cond do
        bets == [] and betting_open?(match) -> "_Be the first on this side_"
        bets == [] -> "_No bets_"
        true -> bettor_lines(bets, count, match)
      end

    payout_label =
      if not betting_open?(match) do
        case Betting.implied_multiplier_bps(match, side) do
          nil -> ""
          bps -> " · pays #{multiplier_label(bps)}×"
        end
      else
        ""
      end

    %{name: "#{Betting.side_label(match, side)} · #{total} 🪙#{payout_label}", value: value, inline: true}
  end

  defp betting_open?(%Match{state: "open"} = match), do: not Betting.locked?(match)
  defp betting_open?(%Match{}), do: false

  defp bettor_lines(bets, count, match) do
    bets
    |> Enum.sort_by(& &1.amount, :desc)
    |> Enum.take(@max_visible_bettors)
    |> Enum.map(fn bet ->
      "#{display_name(bet.user_id, match.guild_id)} · #{bet.amount}"
    end)
    |> append_hidden_count(count)
    |> Enum.join("\n")
  end

  defp append_hidden_count(lines, count) when count > @max_visible_bettors,
    do: lines ++ ["_…and #{count - @max_visible_bettors} more_"]

  defp append_hidden_count(lines, _count), do: lines

  defp payout_lines(%Match{bets: bets}) when bets in [nil, []], do: "_No bets_"

  defp payout_lines(%Match{bets: bets} = match) do
    {won, other} = Enum.split_with(bets, &(&1.status == "won"))

    lines =
      won
      |> Enum.sort_by(&(&1.payout || 0), :desc)
      |> Enum.map(fn bet -> "📈 #{display_name(bet.user_id, match.guild_id)} +#{bet.payout || 0}" end)
      |> Kernel.++(
        other
        |> Enum.sort_by(& &1.amount, :desc)
        |> Enum.map(&payout_line(&1, match))
      )
      |> Enum.take(@max_visible_bettors)

    lines
    |> append_hidden_count(length(bets))
    |> Enum.join("\n")
  end

  defp payout_line(%{status: "lost", amount: amount, user_id: user_id}, match),
    do: "📉 #{display_name(user_id, match.guild_id)} −#{amount}"

  defp payout_line(%{status: "refunded", amount: amount, user_id: user_id}, match),
    do: "↩️ #{display_name(user_id, match.guild_id)} #{amount} refunded"

  defp payout_line(%{amount: amount, user_id: user_id}, match),
    do: "↩️ #{display_name(user_id, match.guild_id)} #{amount} refunded"

  defp refund_lines(%Match{bets: bets}) when bets in [nil, []], do: "_No bets_"

  defp refund_lines(%Match{bets: bets} = match) do
    bets
    |> Enum.sort_by(& &1.amount, :desc)
    |> Enum.take(@max_visible_bettors)
    |> Enum.map(fn bet -> "↩️ #{display_name(bet.user_id, match.guild_id)} #{bet.amount}" end)
    |> append_hidden_count(length(bets))
    |> Enum.join("\n")
  end

  defp bet_button_label(match, side) do
    label = "Bet #{Betting.side_label(match, side)}"

    case Betting.implied_multiplier_bps(match, side) do
      nil -> label
      bps -> "#{label} · #{multiplier_label(bps)}×"
    end
  end

  defp footer_text(%Match{} = match) do
    "Market ##{match.id}"
  end

  defp display_name(discord_id, guild_id) do
    Discord.get_display_name(discord_id, guild_id) || "<@#{discord_id}>"
  end

  defp unix(%DateTime{} = dt), do: DateTime.to_unix(dt)
end
