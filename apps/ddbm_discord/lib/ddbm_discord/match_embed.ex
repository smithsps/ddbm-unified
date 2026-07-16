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
  alias Nostrum.Struct.Component.{ActionRow, Button, TextInput}
  alias Nostrum.Constants.{ButtonStyle, TextInputStyle}

  @green 0x2ECC71
  @yellow 0xF1C40F
  @gray 0x95A5A6

  @amount_input_id "amount"

  def amount_input_id, do: @amount_input_id

  @doc "Builds the embed map for a match."
  def embed(%Match{} = match) do
    bets = match.bets || []
    {win_bets, lose_bets} = Enum.split_with(bets, &(&1.side == "win"))

    %{
      title: title_for(match),
      description: description_for(match),
      color: color_for(match),
      fields: [
        side_field("✅ WIN", win_bets, match.guild_id),
        side_field("❌ LOSE", lose_bets, match.guild_id),
        %{name: "Status", value: status_line(match), inline: false}
      ],
      footer: %{text: footer_text(match)}
    }
  end

  @doc "Builds the component action rows (buttons) for a match's current state."
  def components(%Match{state: "open"} = match) do
    if Betting.locked?(match) do
      # locks_at passed but state not yet flipped: betting is closed.
      []
    else
      [
        ActionRow.action_row([
          Button.interaction_button("Bet WIN", "bet:#{match.id}:win",
            style: ButtonStyle.success()
          ),
          Button.interaction_button("Bet LOSE", "bet:#{match.id}:lose",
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
  def amount_modal(match_id, side, balance \\ nil) do
    side_label = if side == "win", do: "WIN", else: "LOSE"

    placeholder =
      if is_integer(balance), do: "Available balance: #{balance}", else: "e.g. 100"

    %{
      type: 9,
      data: %{
        custom_id: "betmodal:#{match_id}:#{side}",
        title: "Bet on #{side_label}",
        components: [
          ActionRow.action_row(
            TextInput.text_input("Amount (coins)", @amount_input_id,
              style: TextInputStyle.short(),
              placeholder: placeholder,
              required: true
            )
          )
        ]
      }
    }
  end

  ## Internal

  defp title_for(%Match{title: title}), do: "🎲 #{title}"

  defp description_for(%Match{} = match) do
    creator_line =
      if match.auto do
        "🤖 Auto (Riot)"
      else
        "Created by #{display_name(match.created_by, match.guild_id)}"
      end

    subject_line =
      if match.subject_discord_id do
        "Subject: #{display_name(match.subject_discord_id, match.guild_id)}\n"
      else
        ""
      end

    "#{subject_line}#{creator_line}"
  end

  defp status_line(%Match{state: "open"} = match) do
    cond do
      Betting.locked?(match) ->
        "🔒 Betting closed (awaiting lock)"

      match.auto_status == "searching" ->
        "🔎 Watching match history for the result — bets lock <t:#{unix(match.locks_at)}:R>"

      true ->
        "🟢 Open — locks <t:#{unix(match.locks_at)}:R>"
    end
  end

  defp status_line(%Match{state: "locked"} = match) do
    cond do
      Betting.pending_confirmation?(match) ->
        "🟡 Resolution **#{String.upcase(match.outcome)}** pending confirmation"

      match.auto_status == "awaiting_result" ->
        "⏳ Game ended — awaiting result"

      match.auto_status == "searching" ->
        "🔎 Watching match history for the result"

      match.auto_status == "abandoned" ->
        "⚠️ No result arrived — resolve manually"

      true ->
        "🔒 Locked — no more bets"
    end
  end

  defp status_line(%Match{state: "resolved", outcome: outcome}),
    do: "🏁 Resolved — **#{String.upcase(outcome)}**"

  defp status_line(%Match{state: "canceled"}), do: "🚫 Canceled — all bets refunded"

  defp color_for(%Match{state: "open"} = match) do
    if Betting.locked?(match), do: @yellow, else: @green
  end

  defp color_for(%Match{state: "locked"}), do: @yellow
  defp color_for(%Match{state: "resolved"}), do: @gray
  defp color_for(%Match{state: "canceled"}), do: @gray

  defp side_field(label, bets, guild_id) do
    total = bets |> Enum.map(& &1.amount) |> Enum.sum()

    names =
      case bets do
        [] ->
          "_no bets_"

        _ ->
          bets
          |> Enum.map(fn bet -> "#{display_name(bet.user_id, guild_id)} (#{bet.amount})" end)
          |> Enum.join("\n")
      end

    %{name: "#{label} — #{total} coins", value: names, inline: true}
  end

  defp footer_text(%Match{} = match) do
    case Ddbm.Economy.pool_balance(match.guild_id) do
      0 -> "Match ##{match.id}"
      pool -> "Match ##{match.id} · Overflow pool: #{pool} coins"
    end
  end

  defp display_name(discord_id, guild_id) do
    Discord.get_display_name(discord_id, guild_id) || "<@#{discord_id}>"
  end

  defp unix(%DateTime{} = dt), do: DateTime.to_unix(dt)
end
