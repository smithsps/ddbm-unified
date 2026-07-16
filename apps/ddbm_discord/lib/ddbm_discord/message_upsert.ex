defmodule DdbmDiscord.MessageUpsert do
  @moduledoc "Creates or edits one persisted Discord message."

  alias DdbmDiscord.DiscordApi

  @type result :: {:created, term()} | {:updated, term()} | {:error, term()}

  @spec upsert(integer() | String.t(), integer() | String.t() | nil, keyword()) :: result()
  def upsert(channel_id, nil, options) do
    case DiscordApi.create_message(snowflake(channel_id), options) do
      {:ok, message} -> {:created, message}
      {:error, reason} -> {:error, reason}
    end
  end

  def upsert(channel_id, message_id, options) do
    case DiscordApi.edit_message(snowflake(channel_id), snowflake(message_id), options) do
      {:ok, message} -> {:updated, message}
      {:error, reason} -> {:error, reason}
    end
  end

  defp snowflake(value) when is_integer(value), do: value
  defp snowflake(value) when is_binary(value), do: String.to_integer(value)
end
