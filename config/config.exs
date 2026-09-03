# This file is responsible for configuring your umbrella
# and **all applications** and their dependencies with the
# help of the Config module.
#
# Note that all applications in your umbrella share the
# same configuration and dependencies, which is why they
# all use the same configuration file. If you want different
# configurations or dependencies per app, it is best to
# move said applications out of the umbrella.
import Config

# Configure Mix tasks and generators
config :ddbm,
  ecto_repos: [Ddbm.Repo]

# Riot queue ids eligible for auto-betting (default: ranked solo/flex, normal
# draft, quickplay). Overridable via RIOT_BETTING_QUEUES in runtime.exs.
config :ddbm, :riot_betting_queues, [420, 440, 400, 490]
config :ddbm, :riot_auto_watch_limit, 40

config :ddbm, Ddbm.Riot.RateLimiter,
  per_second: 18,
  per_window: 98,
  discovery_per_window: 80

config :ddbm, Ddbm.Riot,
  discovery_poll_seconds: 60,
  tracking_poll_seconds: 120,
  history_poll_seconds: 180,
  result_poll_seconds: 120

config :ddbm, Ddbm.Health, down_grace_seconds: 600

config :ddbm, Ddbm.Workers.HealthCheckWorker,
  enabled: true,
  rung_1_streak: 3,
  rung_2_streak: 6,
  rung_1_cooldown_seconds: 300,
  rung_2_cooldown_seconds: 1_800,
  auto_repair: :on

config :ddbm, :role_menu_role_provider, DdbmDiscord.GuildRoleProvider

config :ddbm, Oban,
  repo: Ddbm.Repo,
  engine: Oban.Engines.Lite,
  notifier: Oban.Notifiers.PG,
  prefix: false,
  queues: [
    # Discord-related jobs
    discord: 3,
    # General background jobs
    default: 10,
    # Future: LoL betting jobs
    betting: 5
  ],
  plugins: [
    {Oban.Plugins.Cron,
     crontab: [
       # Sync Discord members every 7 days at 3am UTC
       {"0 3 */7 * *", Ddbm.Workers.DiscordMemberSyncWorker},
       # Flip open matches to locked once their lock time passes
       {"* * * * *", Ddbm.Workers.MatchLockWorker},
       # Riot auto-betting: open/end-detect/resolve matches from the live feed
       {"* * * * *", Ddbm.Workers.RiotBettingWorker},
       # Refresh cached Riot IDs daily at 4:30am UTC
       {"30 4 * * *", Ddbm.Workers.RiotAccountRefreshWorker},
       # Detect and recover a wedged Discord gateway or REST connection
       {"* * * * *", Ddbm.Workers.HealthCheckWorker}
     ]},
    {Oban.Plugins.Pruner, max_age: 60 * 60 * 24 * 7},
    {Oban.Plugins.Lifeline, rescue_after: :timer.minutes(30)}
  ]

config :ddbm_web,
  ecto_repos: [Ddbm.Repo],
  generators: [context_app: :ddbm]

# Configures the endpoint
config :ddbm_web, DdbmWeb.Endpoint,
  url: [host: "localhost"],
  adapter: Bandit.PhoenixAdapter,
  render_errors: [
    formats: [html: DdbmWeb.ErrorHTML, json: DdbmWeb.ErrorJSON],
    layout: false
  ],
  pubsub_server: Ddbm.PubSub,
  live_view: [signing_salt: "R3a6z6Nf"]

# Configure esbuild
# Nix builds provide the binary via deps.nix override, preventing downloads
config :esbuild,
  version: "0.25.0",
  version_check: false,
  path: Path.expand("../deps/esbuild/bin/esbuild", __DIR__),
  ddbm_web: [
    args:
      ~w(js/app.js --bundle --target=es2022 --outdir=../priv/static/assets/js --external:/fonts/* --external:/images/*),
    cd: Path.expand("../apps/ddbm_web/assets", __DIR__),
    env: %{"NODE_PATH" => Path.expand("../deps", __DIR__)}
  ]

# Configure tailwind
# Nix builds provide the binary via deps.nix override, preventing downloads
config :tailwind,
  version: "4.1.12",
  version_check: false,
  path: Path.expand("../deps/tailwind/bin/tailwindcss", __DIR__),
  ddbm_web: [
    args: ~w(--input=css/app.css --output=../priv/static/assets/css/app.css),
    cd: Path.expand("../apps/ddbm_web/assets", __DIR__)
  ]

# Configures Elixir's Logger
config :logger, :default_formatter,
  format: "$time $metadata[$level] $message\n",
  metadata: [:request_id, :health_check, :verdict, :action]

# Use Jason for JSON parsing in Phoenix
config :phoenix, :json_library, Jason

# Ueberauth OAuth configuration
# OAuth credentials are configured in runtime.exs to load from .env
config :ueberauth, Ueberauth,
  providers: [
    discord: {Ueberauth.Strategy.Discord, []}
  ]

# Nostrum Discord bot configuration
config :nostrum,
  gateway_intents: [
    :guilds,
    :guild_members,
    :guild_messages,
    :message_content,
    :direct_messages,
    :guild_presences,
    # Go Live screen shares are only visible via voice states (self_stream),
    # not presence activities.
    :guild_voice_states
  ],
  request_guild_members: true,
  ffmpeg: nil

# Import environment specific config. This must remain at the bottom
# of this file so it overrides the configuration defined above.
import_config "#{config_env()}.exs"
