defmodule DdbmWeb.PageControllerTest do
  use DdbmWeb.ConnCase

  test "GET /", %{conn: conn} do
    conn = get(conn, ~p"/")
    response = html_response(conn, 200)
    assert response =~ "/auth/discord"
    assert response =~ "Login with Discord"
  end
end
