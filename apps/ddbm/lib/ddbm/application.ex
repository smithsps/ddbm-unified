defmodule Ddbm.Application do
  # See https://hexdocs.pm/elixir/Application.html
  # for more information on OTP Applications
  @moduledoc false

  use Application

  @impl true
  def start(_type, _args) do
    children = [
      Ddbm.Repo,
      {Ecto.Migrator,
       repos: Application.fetch_env!(:ddbm, :ecto_repos), skip: skip_migrations?()},
      {DNSCluster, query: Application.get_env(:ddbm, :dns_cluster_query) || :ignore},
      {Phoenix.PubSub, name: Ddbm.PubSub},
      Ddbm.Health,
      {Task.Supervisor, name: Ddbm.Health.TaskSupervisor},
      {Ddbm.Riot.RateLimiter, Application.get_env(:ddbm, Ddbm.Riot.RateLimiter, [])},
      Ddbm.Riot.MatchCache,
      {Oban, Application.fetch_env!(:ddbm, Oban)},
      Ddbm.Discord.MemberCache
      # Start a worker by calling: Ddbm.Worker.start_link(arg)
      # {Ddbm.Worker, arg}
    ]

    Supervisor.start_link(children, strategy: :one_for_one, name: Ddbm.Supervisor)
  end

  defp skip_migrations?() do
    # By default, sqlite migrations are run when using a release
    System.get_env("RELEASE_NAME") == nil
  end
end
