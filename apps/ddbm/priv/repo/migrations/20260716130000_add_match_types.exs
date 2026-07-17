defmodule Ddbm.Repo.Migrations.AddMatchTypes do
  use Ecto.Migration

  def change do
    alter table(:matches) do
      add :type, :string, null: false, default: "prop"
      add :option_win_label, :string
      add :option_lose_label, :string
    end

    execute(
      "UPDATE matches SET type = 'league' WHERE auto = 1 OR subject_puuid IS NOT NULL OR auto_status IS NOT NULL",
      ""
    )
  end
end
