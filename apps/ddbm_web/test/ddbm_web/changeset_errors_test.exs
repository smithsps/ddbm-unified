defmodule DdbmWeb.ChangesetErrorsTest do
  use ExUnit.Case, async: true

  alias DdbmWeb.ChangesetErrors

  test "humanizes fields and interpolates validation options" do
    changeset =
      {%{}, %{display_name: :string}}
      |> Ecto.Changeset.cast(%{display_name: "x"}, [:display_name])
      |> Ecto.Changeset.validate_length(:display_name, min: 3)

    assert ChangesetErrors.to_sentence(changeset) ==
             "display name should be at least 3 character(s)"
  end
end
