defmodule Ddbm.RoleMenus.RoleProvider do
  @moduledoc "Provides assignable Discord roles for the role-menu admin UI."

  @type role :: %{id: String.t(), name: String.t(), position: integer()}

  @callback list_roles(guild_id :: String.t() | integer()) ::
              {:ok, [role()]} | {:error, term()}
end

defmodule Ddbm.RoleMenus.NoopRoleProvider do
  @moduledoc false
  @behaviour Ddbm.RoleMenus.RoleProvider

  @impl true
  def list_roles(_guild_id), do: {:ok, []}
end
