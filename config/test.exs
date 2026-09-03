import Config

# Configure your database
#
# The MIX_TEST_PARTITION environment variable can be used
# to provide built-in test partitioning in CI environment.
# Run `mix help test` for more information.
config :ddbm, Ddbm.Repo,
  database: Path.expand("../ddbm_test.db", __DIR__),
  pool_size: 5,
  pool: Ecto.Adapters.SQL.Sandbox

# We don't run a server during test. If one is required,
# you can enable the server option below.
config :ddbm_web, DdbmWeb.Endpoint,
  http: [ip: {127, 0, 0, 1}, port: 4002],
  secret_key_base: "kre06njItIKhxXF4t88uAxnRby8VEl7gWYQaDAHbE4STDuOZNceXYcsY7d51pGH3",
  server: false

# Print only warnings and errors during test
config :logger, level: :warning

# Initialize plugs at runtime for faster test compilation
config :phoenix, :plug_init_mode, :runtime

# Enable helpful, but potentially expensive runtime checks
config :phoenix_live_view,
  enable_expensive_runtime_checks: true

# Disable Oban during tests
config :ddbm, Oban,
  testing: :manual,
  queues: false,
  plugins: false

# Disable Discord bot in test
config :ddbm_discord, start_bot: false
config :ddbm, :role_menu_role_provider, Ddbm.RoleMenus.NoopRoleProvider
config :ddbm, Ddbm.Health, down_grace_seconds: 1

config :ddbm, Ddbm.Workers.HealthCheckWorker,
  enabled: false,
  auto_repair: :off,
  probe_timeout_ms: 50

# Route Riot API calls through Req.Test stubs (no real HTTP in tests).
config :ddbm, Ddbm.Riot.Client,
  api_key: "test-riot-key",
  regional_base_url: "http://riot.test",
  platform_base_url: "http://riot.test",
  req_options: [plug: {Req.Test, Ddbm.Riot.Client}]

config :ddbm, Ddbm.Riot.Champions, enabled: false
config :ddbm_discord, DdbmDiscord.ChampionEmojis, enabled: false

# All outbound Discord REST calls go through the DiscordApi seam; tests use a
# Mox mock so nothing ever reaches Discord.
config :ddbm_discord, discord_api: DdbmDiscord.DiscordApiMock
