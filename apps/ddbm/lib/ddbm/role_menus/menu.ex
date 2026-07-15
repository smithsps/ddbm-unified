defmodule Ddbm.RoleMenus.Menu do
  @moduledoc """
  A self-service role menu: a Discord message posted in `channel_id` of
  `guild_id` that lists clickable role options. `discord_message_id` is nil
  until the bot first posts the message, then stored so later edits reuse it.

  Discord ids are stored as strings (project convention).
  """

  use Ecto.Schema
  import Ecto.Changeset

  alias Ddbm.RoleMenus.Option

  @type t :: %__MODULE__{}

  schema "role_menus" do
    field :guild_id, :string
    field :channel_id, :string
    field :title, :string
    field :description, :string
    field :discord_message_id, :string

    has_many :options, Option, foreign_key: :menu_id, preload_order: [asc: :position]

    timestamps(type: :utc_datetime)
  end

  @doc false
  def changeset(menu, attrs) do
    menu
    |> cast(attrs, [:guild_id, :channel_id, :title, :description])
    |> validate_required([:guild_id, :channel_id, :title])
  end

  @doc false
  def message_changeset(menu, attrs) do
    menu
    |> cast(attrs, [:discord_message_id])
  end
end
