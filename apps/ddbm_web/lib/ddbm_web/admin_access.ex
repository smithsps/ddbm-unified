defmodule DdbmWeb.AdminAccess do
  @moduledoc "Shared LiveView authorization for administration pages."

  import Phoenix.LiveView
  use DdbmWeb, :verified_routes

  @doc "LiveView on-mount authorization for the dedicated admin session."
  def on_mount(:require_admin, _params, _session, socket) do
    case require_admin(socket) do
      {:ok, socket} -> {:cont, socket}
      {:error, socket} -> {:halt, socket}
    end
  end

  @doc "Returns whether a user struct or Discord ID belongs to an administrator."
  def admin?(nil), do: false
  def admin?(%{discord_id: discord_id}), do: Ddbm.Admin.admin?(discord_id)
  def admin?(discord_id), do: Ddbm.Admin.admin?(discord_id)

  @doc "Authorizes the socket's current user or returns a redirected socket."
  def require_admin(socket) do
    case socket.assigns.current_user do
      nil ->
        {:error,
         socket
         |> put_flash(:error, "You must be logged in to access the admin panel.")
         |> push_navigate(to: ~p"/")}

      user ->
        if admin?(user) do
          {:ok, socket}
        else
          {:error,
           socket
           |> put_flash(:error, "You are not authorized to access the admin panel.")
           |> push_navigate(to: ~p"/dashboard")}
        end
    end
  end
end
