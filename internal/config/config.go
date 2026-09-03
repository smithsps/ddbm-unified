// Package config loads the deliberately small configuration surface used by
// the Go admin process. It does not know about database credentials or domain
// behaviour; those are supplied by the process composition root.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config contains process configuration. Secrets are intentionally kept as
// strings here so callers can provide them from a secret manager as well as
// the environment.
type Config struct {
	HTTPAddr      string
	PublicBaseURL string
	CookieSecure  bool
	DatabasePath  string

	// The remaining process settings are shared by the Go runtime adapters.
	// They are configuration only; this package does not open the database or
	// start a Discord gateway.
	DiscordBotToken        string
	DiscordMarketChannelID string
	DailyResetHour         int
	ReconcileInterval      time.Duration
	OutboundTimeout        time.Duration
	SessionTTL             time.Duration
	GatewayEnabled         bool

	// DiscordApplicationID is needed to register guild commands and to answer
	// interactions. It is resolved from the gateway when left unset.
	DiscordApplicationID string

	DiscordClientID     string
	DiscordClientSecret string
	DiscordGuildID      string

	// League auto-betting. An empty RiotAPIKey disables the whole integration:
	// no polling, no automatic markets.
	RiotAPIKey       string
	RiotQueues       []int
	RiotWatchLimit   int
	RiotPollInterval time.Duration

	// BettingAlertRoleID is granted to members who opt in to betting alerts and
	// taken back when their opt-in lapses. Empty disables the whole feature.
	BettingAlertRoleID string
	// RecordRoleIDs maps a betting record name to the Discord role that marks
	// its current holder. A record with no configured role is still computed
	// and shown, it just does not move a role.
	RecordRoleIDs map[string]string

	// SessionSecret authenticates state and session cookies. It must be a
	// stable, high-entropy secret shared by every replica.
	SessionSecret string
	AdminUserIDs  map[string]struct{}
}

// Load reads the Go service configuration from the environment.
func Load() (Config, error) {
	reconcile, err := durationOr("GO_RECONCILE_INTERVAL", 5*time.Minute)
	if err != nil {
		return Config{}, err
	}
	outbound, err := durationOr("GO_OUTBOUND_TIMEOUT", 10*time.Second)
	if err != nil {
		return Config{}, err
	}
	sessionTTL, err := durationOr("GO_SESSION_TTL", 8*time.Hour)
	if err != nil {
		return Config{}, err
	}
	resetHour, err := intOr("GO_DAILY_RESET_HOUR", 9)
	if err != nil {
		return Config{}, err
	}
	riotPoll, err := durationOr("GO_RIOT_POLL_INTERVAL", time.Minute)
	if err != nil {
		return Config{}, err
	}
	watchLimit, err := intOr("RIOT_AUTO_WATCH_LIMIT", 40)
	if err != nil {
		return Config{}, err
	}
	queues, err := parseQueues(os.Getenv("RIOT_BETTING_QUEUES"))
	if err != nil {
		return Config{}, err
	}
	c := Config{
		HTTPAddr:               valueOr("GO_HTTP_ADDR", ":8080"),
		PublicBaseURL:          strings.TrimRight(os.Getenv("GO_PUBLIC_BASE_URL"), "/"),
		DatabasePath:           strings.TrimSpace(os.Getenv("GO_DATABASE_PATH")),
		DiscordBotToken:        os.Getenv("DISCORD_BOT_TOKEN"),
		DiscordApplicationID:   strings.TrimSpace(os.Getenv("DISCORD_APP_ID")),
		DiscordMarketChannelID: strings.TrimSpace(os.Getenv("DISCORD_MARKET_CHANNEL_ID")),
		DailyResetHour:         resetHour,
		ReconcileInterval:      reconcile,
		OutboundTimeout:        outbound,
		SessionTTL:             sessionTTL,
		GatewayEnabled:         boolOr("GO_GATEWAY_ENABLED", false),
		DiscordClientID:        strings.TrimSpace(os.Getenv("DISCORD_CLIENT_ID")),
		DiscordClientSecret:    strings.TrimSpace(os.Getenv("DISCORD_CLIENT_SECRET")),
		DiscordGuildID:         strings.TrimSpace(os.Getenv("DISCORD_GUILD_ID")),
		RiotAPIKey:             strings.TrimSpace(os.Getenv("RIOT_API_KEY")),
		RiotQueues:             queues,
		RiotWatchLimit:         watchLimit,
		RiotPollInterval:       riotPoll,
		BettingAlertRoleID:     strings.TrimSpace(os.Getenv("GO_BETTING_ALERT_ROLE_ID")),
		RecordRoleIDs:          recordRoleIDs(),
		SessionSecret:          os.Getenv("GO_SESSION_SECRET"),
		AdminUserIDs:           parseIDs(os.Getenv("GO_ADMIN_USER_IDS")),
	}
	publicURL, err := url.Parse(c.PublicBaseURL)
	if err == nil {
		c.CookieSecure = publicURL.Scheme == "https"
	}
	if raw, set := os.LookupEnv("GO_COOKIE_SECURE"); set {
		c.CookieSecure = boolValue(raw)
	}
	return c, c.Validate()
}

// Validate catches configuration mistakes before the HTTP listener opens.
func (c Config) Validate() error {
	if c.HTTPAddr == "" {
		return errors.New("GO_HTTP_ADDR must not be empty")
	}
	if c.PublicBaseURL == "" {
		return errors.New("GO_PUBLIC_BASE_URL is required")
	}
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("GO_PUBLIC_BASE_URL must be an absolute URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("GO_PUBLIC_BASE_URL must use https (or loopback http for development)")
	}
	if u.Scheme == "http" && !loopbackHost(u.Hostname()) {
		return errors.New("GO_PUBLIC_BASE_URL may use http only with a loopback host")
	}
	if u.Scheme == "https" && !c.CookieSecure {
		return errors.New("GO_COOKIE_SECURE may be false only for loopback http development")
	}
	if u.Scheme == "http" && c.CookieSecure {
		return errors.New("GO_COOKIE_SECURE must be false when GO_PUBLIC_BASE_URL uses http")
	}
	if c.DatabasePath == "" {
		return errors.New("GO_DATABASE_PATH is required")
	}
	if c.DiscordClientID == "" || c.DiscordClientSecret == "" {
		return errors.New("DISCORD_CLIENT_ID and DISCORD_CLIENT_SECRET are required")
	}
	if c.DiscordGuildID == "" {
		return errors.New("DISCORD_GUILD_ID is required")
	}
	if c.DailyResetHour < 0 || c.DailyResetHour > 23 {
		return errors.New("GO_DAILY_RESET_HOUR must be between 0 and 23")
	}
	if c.ReconcileInterval <= 0 || c.OutboundTimeout <= 0 || c.SessionTTL <= 0 {
		return errors.New("GO_RECONCILE_INTERVAL, GO_OUTBOUND_TIMEOUT, and GO_SESSION_TTL must be positive durations")
	}
	if len(c.SessionSecret) < 32 {
		return errors.New("GO_SESSION_SECRET must contain at least 32 bytes")
	}
	if c.RiotAPIKey != "" && c.RiotPollInterval <= 0 {
		return errors.New("GO_RIOT_POLL_INTERVAL must be a positive duration")
	}
	if c.RiotWatchLimit < 0 {
		return errors.New("RIOT_AUTO_WATCH_LIMIT must not be negative")
	}
	if len(c.AdminUserIDs) == 0 {
		return errors.New("GO_ADMIN_USER_IDS must contain at least one Discord user ID")
	}
	return nil
}

// RiotEnabled reports whether League auto-betting should run at all.
func (c Config) RiotEnabled() bool { return c.RiotAPIKey != "" }

// parseQueues reads the comma-separated League queue allowlist. An empty value
// leaves the poller on its defaults.
func parseQueues(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	queues := []int{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		queue, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("RIOT_BETTING_QUEUES must be a comma-separated list of queue IDs: %w", err)
		}
		queues = append(queues, queue)
	}
	return queues, nil
}

// RedirectURL is the callback registered with Discord.
func (c Config) RedirectURL() string { return c.PublicBaseURL + "/auth/discord/callback" }

// IsAdmin performs the allowlist check at request time. It intentionally does
// not make authorization a login-time property.
func (c Config) IsAdmin(userID string) bool {
	_, ok := c.AdminUserIDs[userID]
	return ok
}

// NewSessionSecret returns a printable 32-byte secret suitable for initial
// deployment provisioning. It is never called automatically.
func NewSessionSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func valueOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func boolOr(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	return boolValue(v)
}

func boolValue(v string) bool {
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

func intOr(key string, fallback int) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return i, nil
}

func durationOr(key string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive Go duration", key)
	}
	return d, nil
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseIDs(raw string) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids[id] = struct{}{}
		}
	}
	return ids
}

// recordRoleIDs reads one environment variable per betting record. They are
// separate variables rather than a list so a typo cannot silently shift every
// record onto the wrong role.
func recordRoleIDs() map[string]string {
	out := map[string]string{}
	for record, key := range map[string]string{
		"oracle":      "GO_RECORD_ROLE_ORACLE",
		"hot_hand":    "GO_RECORD_ROLE_HOT_HAND",
		"high_roller": "GO_RECORD_ROLE_HIGH_ROLLER",
	} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			out[record] = value
		}
	}
	return out
}
