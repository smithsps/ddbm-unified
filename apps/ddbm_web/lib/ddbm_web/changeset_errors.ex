defmodule DdbmWeb.ChangesetErrors do
  @moduledoc "Consistent, human-readable presentation for changeset failures."

  @spec to_sentence(Ecto.Changeset.t()) :: String.t()
  def to_sentence(%Ecto.Changeset{} = changeset) do
    changeset
    |> Ecto.Changeset.traverse_errors(fn {message, opts} ->
      Enum.reduce(opts, message, fn {key, value}, text ->
        String.replace(text, "%{#{key}}", to_string(value))
      end)
    end)
    |> Enum.flat_map(fn {field, messages} ->
      Enum.map(messages, &"#{humanize(field)} #{&1}")
    end)
    |> Enum.join(", ")
  end

  defp humanize(field), do: field |> to_string() |> String.replace("_", " ")
end
