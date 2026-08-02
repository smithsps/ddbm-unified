defmodule DdbmDiscord.Commands.Bet do
  @moduledoc """
  Handles the `/bet` command and its subcommands (open, place, lock, resolve,
  cancel). Betting itself is also driven by message-component buttons; see
  `DdbmDiscord.BetInteractions`. All rules live in `Ddbm.Betting`.
  """

  require Logger
  alias Ddbm.Betting
  alias Ddbm.Economy.Config
  alias DdbmDiscord.Helpers.Interaction, as: Helper

  def execute(interaction) do
    case Helper.get_subcommand(interaction) do
      "league" -> open(interaction, "league")
      "prop" -> open(interaction, "prop")
      "place" -> place(interaction)
      "mine" -> mine(interaction)
      "faq" -> faq(interaction)
      "lock" -> manage(interaction, :lock)
      "resolve" -> resolve(interaction)
      "cancel" -> manage(interaction, :cancel)
      _ -> Helper.reply_ephemeral(interaction, "Unknown subcommand.")
    end
  end

  @doc """
  Human-readable message for a `Ddbm.Betting` error reason. Shared with the
  button/modal interaction handlers.
  """
  def error_message(reason) do
    case reason do
      :locked ->
        "🔒 Betting is closed for this match."

      :not_found ->
        "That match doesn't exist."

      :invalid_side ->
        "Side must be `win` or `lose`."

      :invalid_amount ->
        "Please enter a positive whole-number amount."

      :subject_must_bet_win ->
        "The subject can only back themselves (the first option)."

      :invalid_type ->
        "Unknown match type."

      :invalid_labels ->
        "Provide two different option labels (or neither)."

      :labels_not_allowed ->
        "League matches are always WIN/LOSE."

      :already_bet ->
        "You've already placed a bet on this match."

      :other_side ->
        "You already bet on the other side — top-ups must stay on the same side."

      :insufficient_balance ->
        "You don't have enough coins for that bet."

      :unauthorized ->
        "You're not allowed to do that."

      :not_open ->
        "This match isn't open."

      :not_resolvable ->
        "This match can't be resolved right now."

      :not_cancelable ->
        "This match can't be canceled right now."

      :not_pending ->
        "This match isn't awaiting confirmation."

      :cannot_self_confirm ->
        "You resolved this match — someone else must confirm it."

      :invalid_outcome ->
        "Outcome must be `win` or `lose`."

      :tracking_requires_subject ->
        "Choose a subject to auto-resolve this match."

      :subject_not_linked ->
        "That subject does not have an enabled Riot link."

      :subject_has_no_puuids ->
        "That subject's Riot link has no accounts."

      :riot_unavailable ->
        "Riot integration is unavailable, so automatic resolution cannot be enabled."

      :tracked_lock_too_late ->
        "Auto-resolved markets must lock within #{Config.tracked_lock_deadline_minutes()} minutes of being opened."

      _ ->
        "Something went wrong."
    end
  end

  ## Subcommands

  defp open(interaction, type) do
    user_id = to_string(interaction.member.user_id)
    guild_id = to_string(interaction.guild_id)
    title = Helper.get_subcommand_option(interaction, "title")
    subject = Helper.get_subcommand_option(interaction, "subject")
    locks_in = Helper.get_subcommand_option(interaction, "locks_in")

    attrs = %{
      type: type,
      guild_id: guild_id,
      title: title,
      created_by: user_id,
      subject_discord_id: subject && to_string(subject),
      locks_in_minutes: locks_in,
      option_win_label: Helper.get_subcommand_option(interaction, "option_yes"),
      option_lose_label: Helper.get_subcommand_option(interaction, "option_no")
    }

    case Betting.open_match(attrs) do
      {:ok, match} ->
        Helper.reply_ephemeral(
          interaction,
          "🎲 Opened match ##{match.id}: **#{match.title}**. The board will appear shortly."
        )

      {:error, :too_many_open_matches} ->
        Helper.reply_ephemeral(interaction, "You already have too many open matches.")

      {:error, reason} ->
        Helper.reply_ephemeral(interaction, error_message(reason))
    end
  end

  defp place(interaction) do
    user_id = to_string(interaction.member.user_id)
    guild_id = to_string(interaction.guild_id)
    side = Helper.get_subcommand_option(interaction, "side")
    amount = Helper.get_subcommand_option(interaction, "amount")

    case lookup_match(interaction, guild_id, :open) do
      nil ->
        Helper.reply_ephemeral(interaction, "No open match found to bet on.")

      match ->
        existing_bet = Betting.get_user_bet(match.id, user_id)

        case Betting.place_bet(match, user_id, side, amount) do
          {:ok, bet} ->
            reply =
              if existing_bet do
                "✅ Added **#{amount}** on **#{Betting.side_label(match, side)}** — your stake is now **#{bet.amount}**."
              else
                "✅ Bet **#{amount}** on **#{Betting.side_label(match, side)}** for match ##{match.id}."
              end

            Helper.reply_ephemeral(
              interaction,
              reply
            )

          {:error, reason} ->
            Helper.reply_ephemeral(interaction, error_message(reason))
        end
    end
  end

  defp mine(interaction) do
    user_id = to_string(interaction.member.user_id)
    guild_id = to_string(interaction.guild_id)
    bets = Betting.list_user_active_bets(guild_id, user_id)

    message =
      case bets do
        [] ->
          "You don't have any active bets."

        _ ->
          lines =
            bets
            |> Enum.take(10)
            |> Enum.map(fn bet ->
              estimate = Betting.potential_payout(bet.match, bet)
              title = String.slice(bet.match.title, 0, 60)

              "• Match ##{bet.match.id} **#{title}** — " <>
                "#{Betting.side_label(bet.match, bet.side)} · #{bet.amount} escrowed · " <>
                "estimated #{estimate.winnings} profit if it wins"
            end)

          "🎟️ **Your active bets**\n" <> Enum.join(lines, "\n")
      end

    Helper.reply_ephemeral(interaction, message)
  end

  defp faq(interaction) do
    house = Config.house_match_per_person()
    multiple = Config.max_payout_multiple()

    Helper.reply_ephemeral(
      interaction,
      """
      🎲 **Betting FAQ**
      • Pick one side per market. You can top up that side until betting locks.
      • Your stake is held while the market is active. Winners receive their stake back plus profit; canceled markets are refunded.
      • The house can match up to **#{house}** coins per bettor. Profit from the other side is capped at **#{multiple}×** your stake.
      • **Call** balances an uneven market on its trailing side. **Raise** adds 150% of the Call amount, rounded up.
      • The **🔔** toggles new-market alerts for you until the next **09:00 UTC** reset.
      • League markets are settled automatically from Riot. Manually resolved markets may require confirmation when the resolver has a stake.
      • Use `/bet mine` for active bets, `/balance` for available coins, and `/daily` after the daily reset.
      """
    )
  end

  defp resolve(interaction) do
    actor = to_string(interaction.member.user_id)
    guild_id = to_string(interaction.guild_id)
    outcome = Helper.get_subcommand_option(interaction, "outcome")

    case lookup_match(interaction, guild_id, :manage) do
      nil ->
        Helper.reply_ephemeral(interaction, "No match found to resolve.")

      match ->
        case Betting.resolve_match(match, outcome, actor) do
          {:ok, :resolved, updated} ->
            Helper.reply_ephemeral(
              interaction,
              "🏁 Match ##{updated.id} resolved **#{Betting.side_label(updated, outcome)}**. Winners paid out."
            )

          {:ok, :pending_confirmation, updated} ->
            Helper.reply_ephemeral(
              interaction,
              "🟡 You have a stake, so match ##{updated.id} is **pending confirmation** by another bettor or an admin before payout."
            )

          {:error, reason} ->
            Helper.reply_ephemeral(interaction, error_message(reason))
        end
    end
  end

  defp manage(interaction, action) do
    actor = to_string(interaction.member.user_id)
    guild_id = to_string(interaction.guild_id)

    case lookup_match(interaction, guild_id, :manage) do
      nil ->
        Helper.reply_ephemeral(interaction, "No match found to manage.")

      match ->
        result =
          case action do
            :lock -> Betting.lock_match(match, actor)
            :cancel -> Betting.cancel_match(match, actor)
          end

        case result do
          {:ok, updated} ->
            Helper.reply_ephemeral(
              interaction,
              "Match ##{updated.id} is now **#{updated.state}**."
            )

          {:error, reason} ->
            Helper.reply_ephemeral(interaction, error_message(reason))
        end
    end
  end

  ## Helpers

  defp lookup_match(interaction, guild_id, mode) do
    case Helper.get_subcommand_option(interaction, "match") do
      nil ->
        case mode do
          :open ->
            Betting.latest_open_match(guild_id)

          :manage ->
            Betting.latest_manageable_match(guild_id, to_string(interaction.member.user_id))
        end

      id when is_integer(id) ->
        Betting.get_match(id, guild_id)

      _ ->
        nil
    end
  end
end
