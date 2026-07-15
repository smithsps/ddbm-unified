defmodule Ddbm.RoleMenus.Option do
  @moduledoc """
  One role choice in a `Ddbm.RoleMenus.Menu`: the private panel renders a button
  labelled `label` (with an optional decorative `emoji`) that toggles `role_id`
  for the clicker.

  `menu_id`/`role_id` are set programmatically, never through `cast`.
  """

  use Ecto.Schema
  import Ecto.Changeset

  alias Ddbm.RoleMenus.Menu

  @type t :: %__MODULE__{}

  schema "role_menu_options" do
    field :label, :string
    field :emoji, :string
    field :role_id, :string
    field :position, :integer, default: 0

    belongs_to :menu, Menu

    timestamps(type: :utc_datetime)
  end

  @doc false
  def changeset(option, attrs) do
    option
    |> cast(attrs, [:label, :emoji, :position])
    |> validate_required([:label])
    |> unique_constraint([:menu_id, :role_id],
      name: :role_menu_options_menu_id_role_id_index,
      message: "role is already in this menu"
    )
    |> foreign_key_constraint(:menu_id)
  end
end
