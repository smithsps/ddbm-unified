defmodule DdbmDiscord.Commands do
  @moduledoc """
  Defines Discord slash commands for the bot.
  """

  alias Ddbm.Tokens.Token

  @doc """
  Returns all command definitions to register with Discord.
  """
  def all do
    [
      give_command(),
      token_command(),
      register_command(),
      unregister_command(),
      balance_command(),
      daily_command(),
      bet_command()
    ]
  end

  defp balance_command do
    %{
      name: "balance",
      description: "Check your coin balance and remaining bet allowance."
    }
  end

  defp daily_command do
    %{
      name: "daily",
      description: "Claim your daily coins."
    }
  end

  defp bet_command do
    %{
      name: "bet",
      description: "Open, place, and manage coin wagers.",
      options: [
        %{
          type: 1,
          name: "league",
          description: "Open an auto-resolved wager on someone's next League game.",
          options: [
            %{type: 6, name: "subject", description: "Whose game is this?", required: true},
            %{
              type: 4,
              name: "locks_in",
              description: "Minutes until lock (default and max 5).",
              required: false
            },
            %{type: 3, name: "title", description: "Custom title (optional).", required: false}
          ]
        },
        %{
          type: 1,
          name: "prop",
          description: "Open a one-off wager (YES/NO or two custom options).",
          options: [
            %{type: 3, name: "title", description: "What's being wagered on?", required: true},
            %{type: 4, name: "locks_in", description: "Minutes until lock.", required: false},
            %{
              type: 3,
              name: "option_yes",
              description: "Label for the first option (default YES).",
              required: false
            },
            %{
              type: 3,
              name: "option_no",
              description: "Label for the second option (default NO).",
              required: false
            },
            %{
              type: 6,
              name: "subject",
              description: "Optional: who this is about (they can only back themselves).",
              required: false
            }
          ]
        },
        %{
          type: 1,
          name: "place",
          description: "Place a bet on a match.",
          options: [
            %{
              type: 3,
              name: "side",
              description: "Bet on win or lose.",
              required: true,
              choices: side_choices()
            },
            %{type: 4, name: "amount", description: "Coins to stake.", required: true},
            %{
              type: 4,
              name: "match",
              description: "Match id (defaults to the latest open match).",
              required: false
            }
          ]
        },
        %{
          type: 1,
          name: "mine",
          description: "Show your active bets and estimated returns."
        },
        %{
          type: 1,
          name: "faq",
          description: "Explain betting rules, payouts, shortcuts, and alerts."
        },
        %{
          type: 1,
          name: "lock",
          description: "Lock betting on your match (creator/admin).",
          options: [match_option()]
        },
        %{
          type: 1,
          name: "resolve",
          description: "Resolve your match (creator/admin).",
          options: [
            %{
              type: 3,
              name: "outcome",
              description: "The winning side.",
              required: true,
              choices: side_choices()
            },
            match_option()
          ]
        },
        %{
          type: 1,
          name: "cancel",
          description: "Cancel your match and refund bets (creator/admin).",
          options: [match_option()]
        }
      ]
    }
  end

  defp match_option do
    %{
      type: 4,
      name: "match",
      description: "Match id (defaults to your most recent match).",
      required: false
    }
  end

  defp side_choices do
    [
      %{name: "Win", value: "win"},
      %{name: "Lose", value: "lose"}
    ]
  end

  defp give_command do
    %{
      name: "give",
      description: "Gift a token to a user.",
      options: [
        %{
          type: 6,
          name: "user",
          description: "The user receiving the token.",
          required: true
        },
        %{
          type: 3,
          name: "token",
          description: "The token type you're giving.",
          required: true,
          choices: token_choices()
        }
      ]
    }
  end

  defp token_command do
    %{
      name: "token",
      description: "Give and receive tokens from others.",
      options: [
        %{
          type: 1,
          name: "check",
          description: "Check how many tokens you have."
        },
        %{
          type: 1,
          name: "leaderboard",
          description: "See the leaders of each token.",
          options: [
            %{
              type: 3,
              name: "token",
              description: "Filter by token type.",
              required: false,
              choices: token_choices()
            }
          ]
        }
      ]
    }
  end

  defp register_command do
    %{
      name: "register",
      description: "Register to get bot notifications."
    }
  end

  defp unregister_command do
    %{
      name: "unregister",
      description: "Remove yourself from bot notifications."
    }
  end

  defp token_choices do
    Token.all()
    |> Enum.map(fn token ->
      %{name: "#{token.icon} #{token.name}", value: token.id}
    end)
  end
end
