defmodule Ddbm.EctoHelpers do
  @moduledoc """
  Shared helpers for building Ecto queries.
  """

  @doc """
  Escapes special characters in a user-supplied `LIKE` pattern.

  SQLite's `LIKE` treats `%` and `_` as wildcards and has no default escape
  character, so the escaped pattern must be used with an explicit
  `ESCAPE` backslash clause. This escapes the escape character itself as well
  as the two wildcards. Callers wrap the result in a fragment such as
  `fragment("? LIKE ? ESCAPE '\\\\'", field, ^pattern)`.
  """
  @spec escape_like(String.t()) :: String.t()
  def escape_like(input) when is_binary(input) do
    input
    |> String.replace("\\", "\\\\")
    |> String.replace("%", "\\%")
    |> String.replace("_", "\\_")
  end
end
