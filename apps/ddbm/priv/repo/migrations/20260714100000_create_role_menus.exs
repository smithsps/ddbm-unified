defmodule Ddbm.Repo.Migrations.CreateRoleMenus do
  use Ecto.Migration

  def change do
    create table(:role_menus) do
      add :guild_id, :string, null: false
      add :channel_id, :string, null: false
      add :title, :string, null: false
      add :description, :string
      add :discord_message_id, :string

      timestamps(type: :utc_datetime)
    end

    create table(:role_menu_options) do
      add :menu_id, references(:role_menus, on_delete: :delete_all), null: false
      add :label, :string, null: false
      add :emoji, :string
      add :role_id, :string, null: false
      add :position, :integer, null: false, default: 0

      timestamps(type: :utc_datetime)
    end

    create index(:role_menu_options, [:menu_id])
    create unique_index(:role_menu_options, [:menu_id, :role_id])
  end
end
