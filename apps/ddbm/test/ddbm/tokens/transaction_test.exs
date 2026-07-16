defmodule Ddbm.Tokens.TransactionTest do
  use ExUnit.Case, async: true

  alias Ddbm.Tokens.Transaction

  test "uses UUID primary keys" do
    assert Transaction.__schema__(:type, :id) == :binary_id
    assert Transaction.__schema__(:autogenerate_id) == {:id, :id, :binary_id}
  end
end
