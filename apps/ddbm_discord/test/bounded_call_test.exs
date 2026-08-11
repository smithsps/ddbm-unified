defmodule DdbmDiscord.BoundedCallTest do
  use ExUnit.Case, async: true

  alias DdbmDiscord.BoundedCall

  setup do
    sup = start_supervised!({Task.Supervisor, name: nil})
    {:ok, supervisor: sup}
  end

  test "returns the function's result on normal completion", %{supervisor: sup} do
    assert BoundedCall.run(fn -> {:ok, :done} end, supervisor: sup) == {:ok, :done}
  end

  test "returns {:error, :timeout} without crashing the caller when the call hangs", %{
    supervisor: sup
  } do
    assert BoundedCall.run(fn -> Process.sleep(:infinity) end,
             supervisor: sup,
             timeout_ms: 50
           ) == {:error, :timeout}
  end

  test "returns {:error, reason} without crashing the caller when the call raises", %{
    supervisor: sup
  } do
    assert {:error, {%RuntimeError{message: "boom"}, _stacktrace}} =
             BoundedCall.run(fn -> raise "boom" end, supervisor: sup)
  end
end
