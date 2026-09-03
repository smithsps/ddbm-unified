package config

import (
	"testing"
	"time"
)

func TestValidateAcceptsLoopbackHTTPForDevelopment(t *testing.T) {
	c := validConfig()
	c.PublicBaseURL, c.CookieSecure = "http://127.0.0.1:8080", false
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsInsecurePublicHTTP(t *testing.T) {
	c := validConfig()
	c.PublicBaseURL, c.CookieSecure = "http://admin.example.test", false
	if err := c.Validate(); err == nil {
		t.Fatal("Validate() accepted public HTTP")
	}
}

func TestValidateRejectsInvalidResetHour(t *testing.T) {
	c := validConfig()
	c.DailyResetHour = 24
	if err := c.Validate(); err == nil {
		t.Fatal("Validate() accepted an invalid reset hour")
	}
}

func validConfig() Config {
	return Config{HTTPAddr: ":8080", PublicBaseURL: "https://admin.example.test", CookieSecure: true, DatabasePath: "file:ddbm.db", DiscordBotToken: "bot", DiscordMarketChannelID: "1", DailyResetHour: 9, ReconcileInterval: time.Minute, OutboundTimeout: time.Second, SessionTTL: time.Hour, DiscordClientID: "client", DiscordClientSecret: "secret", DiscordGuildID: "guild", SessionSecret: "01234567890123456789012345678901", AdminUserIDs: map[string]struct{}{"admin": {}}}
}
