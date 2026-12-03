// Command ddbm is the single deployable process: it serves the admin UI and
// /healthz, handles Discord interactions, and reconciles market boards. It is
// the composition root — the only place that knows about every adapter at once.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/app"
	"github.com/smithsps/ddbm-unified/internal/config"
	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/httpadmin"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("ddbm stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	// Admin authorization needs an authoritative guild lookup, which is a bot
	// REST call, so the token is required even when the gateway is disabled.
	if cfg.DiscordBotToken == "" {
		return errors.New("DISCORD_BOT_TOKEN is required: admin access checks guild membership through the Discord API")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := sqlite.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer store.Close()
	if err := store.SetResetHour(cfg.DailyResetHour); err != nil {
		return err
	}
	logger.Info("database ready", "path", cfg.DatabasePath, "reset_hour_utc", cfg.DailyResetHour)

	session, err := discordgo.New("Bot " + cfg.DiscordBotToken)
	if err != nil {
		return fmt.Errorf("create Discord session: %w", err)
	}
	session.Client.Timeout = cfg.OutboundTimeout
	rest := discord.NewREST(session, cfg.DiscordApplicationID)
	rest.Timeout = cfg.OutboundTimeout

	service := &app.Service{
		Store: store, Discord: rest, Clock: ports.SystemClock{},
		GuildID: cfg.DiscordGuildID, MarketChannelID: cfg.DiscordMarketChannelID,
		Admins: cfg.AdminUserIDs, Logger: logger,
		AlertRoleID: cfg.BettingAlertRoleID, RecordRoleIDs: cfg.RecordRoleIDs,
	}

	var riotAPI riot.API
	var riotAdmin httpadmin.RiotService
	if cfg.RiotEnabled() {
		client := riot.New(cfg.RiotAPIKey, cfg.OutboundTimeout)
		riotAPI = client
		service.RiotAPI = client
		riotAdmin = app.AdminRiot{Service: service, API: client}
		champions := riot.NewChampions(cfg.OutboundTimeout, logger)
		champions.RatesURL = riot.MerakiRatesURL
		service.Champions = champions
		service.ChampionEmojis = &app.ChampionEmojis{Discord: rest, Champions: champions, Clock: service.Clock}
		service.RoleEmojis = &app.RoleEmojis{Discord: rest, Clock: service.Clock}
	}

	var botUserID string
	if cfg.GatewayEnabled {
		if botUserID, err = openGateway(ctx, session, rest, service, cfg, logger); err != nil {
			return err
		}
		service.BotUserID = botUserID
		defer session.Close()
	} else {
		logger.Warn("Discord gateway is disabled; slash commands will not be served")
	}

	server, err := httpadmin.New(cfg, httpadmin.Dependencies{
		OAuth: httpadmin.DiscordOAuth{
			ClientID: cfg.DiscordClientID, ClientSecret: cfg.DiscordClientSecret,
			RedirectURL: cfg.RedirectURL(), HTTPClient: &http.Client{Timeout: cfg.OutboundTimeout},
		},
		Membership:    app.Membership{Discord: rest},
		Economy:       app.AdminEconomy{Service: service},
		Markets:       app.AdminMarkets{Service: service},
		Riot:          riotAdmin,
		RoleMenus:     app.AdminRoleMenus{Service: service},
		Schema:        app.SchemaCheck{Store: store},
		DiscordStatus: app.DiscordStatus{Discord: rest, GuildID: cfg.DiscordGuildID, BotUserID: botUserID, Gateway: cfg.GatewayEnabled},
		Clock:         ports.SystemClock{},
	})
	if err != nil {
		return fmt.Errorf("build admin server: %w", err)
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           server.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	listenErr := make(chan error, 1)
	go func() {
		logger.Info("admin server listening", "addr", cfg.HTTPAddr, "public", cfg.PublicBaseURL)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			listenErr <- err
		}
		close(listenErr)
	}()

	go reconcileLoop(ctx, service, cfg.ReconcileInterval, logger)

	switch {
	case !cfg.RiotEnabled():
		logger.Info("League auto-betting disabled: RIOT_API_KEY is not set")
	case !cfg.GatewayEnabled:
		// Without the gateway there are no interactions, so an automatically
		// opened market would be a board nobody could bet on.
		logger.Warn("League auto-betting idle: it needs DISCORD_GATEWAY_ENABLED to serve bets")
	default:
		poller := app.NewRiotPoller(service, riotAPI, cfg.RiotQueues, cfg.RiotWatchLimit)
		logger.Info("League auto-betting enabled", "queues", poller.Queues, "watch_limit", poller.WatchLimit, "interval", cfg.RiotPollInterval)
		go riotLoop(ctx, poller, cfg.RiotPollInterval, logger)
	}

	select {
	case err := <-listenErr:
		if err != nil {
			return fmt.Errorf("admin server: %w", err)
		}
	case <-ctx.Done():
		logger.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down admin server: %w", err)
	}
	return nil
}

// openGateway connects the bot, resolves the application ID if it was not
// configured, and registers the guild command set.
func openGateway(ctx context.Context, session *discordgo.Session, rest *discord.REST, service *app.Service, cfg config.Config, logger *slog.Logger) (string, error) {
	dispatcher := discord.Dispatcher{Discord: rest, Handler: service, HandlerTimeout: 30 * time.Second}
	session.AddHandler(func(_ *discordgo.Session, event *discordgo.InteractionCreate) {
		handleCtx, cancel := context.WithTimeout(context.Background(), cfg.OutboundTimeout+5*time.Second)
		defer cancel()
		if err := dispatcher.Handle(handleCtx, event); err != nil {
			logger.Error("could not acknowledge a Discord interaction", "error", err)
		}
	})
	session.AddHandler(func(_ *discordgo.Session, event *discordgo.VoiceStateUpdate) {
		if event.VoiceState == nil || event.GuildID != cfg.DiscordGuildID || event.ChannelID == "" || (event.Member != nil && event.Member.User != nil && event.Member.User.Bot) {
			return
		}
		displayName := ""
		if event.Member != nil {
			displayName = event.Member.Nick
			if event.Member.User != nil {
				if displayName == "" {
					displayName = event.Member.User.GlobalName
				}
				if displayName == "" {
					displayName = event.Member.User.Username
				}
			}
		}
		handleCtx, cancel := context.WithTimeout(context.Background(), cfg.OutboundTimeout*3)
		defer cancel()
		if err := service.HandleVoiceJoin(handleCtx, ports.VoiceJoin{GuildID: event.GuildID, UserID: event.UserID, DisplayName: displayName, ChannelID: event.ChannelID}); err != nil {
			logger.Error("could not handle voice hub join", "user", event.UserID, "channel", event.ChannelID, "error", err)
		}
	})
	// Guild snapshots and voice states need no privileged intents.
	session.Identify.Intents = discordgo.IntentsGuilds | discordgo.IntentsGuildVoiceStates
	service.Voice = discord.VoiceStates{State: session.State}
	if err := session.Open(); err != nil {
		return "", fmt.Errorf("open Discord gateway: %w", err)
	}
	applicationID := cfg.DiscordApplicationID
	if applicationID == "" && session.State != nil && session.State.User != nil {
		applicationID = session.State.User.ID
		rest.ApplicationID = applicationID
	}
	botUserID := ""
	if session.State != nil && session.State.User != nil {
		botUserID = session.State.User.ID
	}
	if applicationID == "" {
		logger.Error("no Discord application ID: slash commands were not registered")
		return botUserID, nil
	}
	registerCtx, cancel := context.WithTimeout(ctx, cfg.OutboundTimeout+5*time.Second)
	defer cancel()
	if err := rest.RegisterGuildCommands(registerCtx, cfg.DiscordGuildID, discord.GuildCommands()); err != nil {
		// A failed sync leaves the previously registered commands in place, so
		// it is worth reporting but not worth refusing to start over.
		logger.Error("could not register guild commands", "error", err)
	} else {
		logger.Info("registered guild commands", "guild", cfg.DiscordGuildID)
	}
	return botUserID, nil
}

// riotLoop polls Riot on its own cadence: discovery has to be quick enough to
// open a market while a game is still young enough to bet on.
func riotLoop(ctx context.Context, poller *app.RiotPoller, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		passCtx, cancel := context.WithTimeout(ctx, interval)
		if err := poller.Tick(passCtx); err != nil {
			logger.Error("Riot polling pass had failures", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reconcileLoop runs the market-board reconciliation on a fixed interval. The
// first pass runs immediately so a restart repairs anything missed while the
// process was down.
func reconcileLoop(ctx context.Context, service *app.Service, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		passCtx, cancel := context.WithTimeout(ctx, interval)
		if err := service.Reconcile(passCtx); err != nil {
			logger.Error("reconciliation pass had failures", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
