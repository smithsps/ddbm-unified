defmodule DdbmDiscord.DataCase do
  @moduledoc """
  Test case for bot tests that hit the database (through `Ddbm` contexts) and
  stub Discord REST calls via `DdbmDiscord.DiscordApiMock`.

  Non-async tests get a shared sandbox connection, so calls from spawned
  processes (e.g. `DdbmDiscord.MatchBoard`) also see test data.
  """

  use ExUnit.CaseTemplate

  using do
    quote do
      import Mox
      import DdbmDiscord.DataCase

      alias Ddbm.Repo
      alias DdbmDiscord.DiscordApiMock

      setup :verify_on_exit!
    end
  end

  setup tags do
    pid = Ecto.Adapters.SQL.Sandbox.start_owner!(Ddbm.Repo, shared: not tags[:async])
    on_exit(fn -> Ecto.Adapters.SQL.Sandbox.stop_owner(pid) end)
    :ok
  end

  @doc """
  Builds a minimal button-click interaction (type 3) as the consumer sees it.
  """
  def button_interaction(custom_id, user_id, guild_id \\ 42) do
    %{
      type: 3,
      user: nil,
      guild_id: guild_id,
      member: %{user_id: user_id},
      data: %{custom_id: custom_id}
    }
  end

  @doc """
  Builds a minimal modal-submit interaction (type 5) with one text input.
  """
  def modal_interaction(custom_id, user_id, input_id, value, guild_id \\ 42) do
    %{
      type: 5,
      user: nil,
      guild_id: guild_id,
      member: %{user_id: user_id},
      data: %{
        custom_id: custom_id,
        components: [%{components: [%{custom_id: input_id, value: value}]}]
      }
    }
  end
end
