package httpadmin

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/smithsps/ddbm-unified/internal/app"
	"github.com/smithsps/ddbm-unified/internal/config"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

//go:embed assets/logo.svg assets/logo.png
var staticAssets embed.FS

// Dependencies are adapters supplied by the composition root. Every field is
// an interface to preserve the boundary between HTTP and domain/storage code.
type Dependencies struct {
	OAuth         OAuthClient
	Membership    GuildMembership
	Economy       EconomyService
	Markets       MarketService
	Riot          RiotService
	RoleMenus     RoleMenuService
	Schema        SchemaChecker
	DiscordStatus DiscordStatusProvider
	Clock         ports.Clock
}

// Server owns the admin router and its authentication primitives.
type Server struct {
	cfg                    config.Config
	oauth                  OAuthClient
	membership             GuildMembership
	economy                EconomyService
	markets                MarketService
	riot                   RiotService
	roleMenus              RoleMenuService
	schema                 SchemaChecker
	discordStatus          DiscordStatusProvider
	codec                  sessionCodec
	cookieSecure           bool
	clock                  ports.Clock
	login, dashboard, list *template.Template
	riotPage, rolesPage    *template.Template
}

// New validates dependencies and returns a fully configured router owner.
func New(cfg config.Config, deps Dependencies) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if deps.OAuth == nil || deps.Membership == nil || deps.Economy == nil || deps.Markets == nil || deps.Schema == nil {
		return nil, errors.New("httpadmin: OAuth, Membership, Economy, Markets, and Schema dependencies are required")
	}
	login, err := loginTemplate()
	if err != nil {
		return nil, fmt.Errorf("parse login template: %w", err)
	}
	dashboard, err := dashboardTemplate()
	if err != nil {
		return nil, fmt.Errorf("parse dashboard template: %w", err)
	}
	list, err := marketsTemplate()
	if err != nil {
		return nil, fmt.Errorf("parse markets template: %w", err)
	}
	riotPage, err := riotTemplate()
	if err != nil {
		return nil, fmt.Errorf("parse riot template: %w", err)
	}
	rolesPage, err := rolesTemplate()
	if err != nil {
		return nil, fmt.Errorf("parse roles template: %w", err)
	}
	clock := deps.Clock
	if clock == nil {
		clock = ports.SystemClock{}
	}
	return &Server{cfg: cfg, oauth: deps.OAuth, membership: deps.Membership, economy: deps.Economy, markets: deps.Markets, riot: deps.Riot, roleMenus: deps.RoleMenus, schema: deps.Schema, discordStatus: deps.DiscordStatus, codec: sessionCodec{key: []byte(cfg.SessionSecret)}, cookieSecure: cfg.CookieSecure, clock: clock, login: login, dashboard: dashboard, list: list, riotPage: riotPage, rolesPage: rolesPage}, nil
}

// Router exposes public health and authentication routes plus the protected
// administration routes.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(securityHeaders)
	r.Get("/assets/logo.svg", func(w http.ResponseWriter, r *http.Request) {
		logo, err := staticAssets.ReadFile("assets/logo.svg")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(logo)
	})
	r.Get("/assets/logo.png", func(w http.ResponseWriter, r *http.Request) {
		logo, err := staticAssets.ReadFile("assets/logo.png")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(logo)
	})
	r.Get("/", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/admin", http.StatusFound) })
	r.Get("/healthz", s.health)
	r.Get("/login", s.loginPage)
	r.Get("/auth/discord", s.beginOAuth)
	r.Get("/auth/discord/callback", s.oauthCallback)
	r.Post("/auth/logout", s.logout)
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdmin)
		r.Get("/admin", s.dashboardPage)
		r.Post("/admin/economy/adjust", s.adjustEconomy)
		r.Get("/admin/markets", s.marketList)
		r.Post("/admin/markets/recover", s.recoverMarket)
		if s.roleMenus != nil {
			r.Get("/admin/roles", s.roleMenuList)
			r.Post("/admin/roles/create", s.createRoleMenu)
			r.Post("/admin/roles/delete", s.deleteRoleMenu)
			r.Post("/admin/roles/publish", s.publishRoleMenu)
			r.Post("/admin/roles/options/add", s.addRoleMenuOption)
			r.Post("/admin/roles/options/remove", s.removeRoleMenuOption)
		}
		if s.riot != nil {
			r.Get("/admin/riot", s.riotList)
			r.Post("/admin/riot/link", s.linkRiotAccount)
			r.Post("/admin/riot/watch", s.setRiotWatch)
			r.Post("/admin/riot/unlink", s.unlinkRiotAccount)
		}
	})
	return r
}

type page struct {
	Title, UserID, CSRF, Notice, Error string
	Markets                            []app.MarketView
	RiotAccounts                       []app.RiotAccountView
	Platforms                          []string
	RoleMenus                          []app.RoleMenuView
	GuildRoles                         []app.GuildRoleView
	// RiotEnabled and RolesEnabled drive the navigation links. A section whose
	// dependency was not supplied is hidden rather than rendered broken.
	RiotEnabled  bool
	RolesEnabled bool
}

// newPage seeds the fields every rendered page needs: who is signed in, their
// CSRF token, and which optional sections exist.
func (s *Server) newPage(r *http.Request, title string) page {
	current := sessionFrom(r)
	return page{
		Title: title, UserID: current.UserID, CSRF: current.CSRF,
		RiotEnabled: s.riot != nil, RolesEnabled: s.roleMenus != nil,
	}
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, s.login, "login", page{Title: "DDbM admin"})
}

func (s *Server) beginOAuth(w http.ResponseWriter, r *http.Request) {
	state, err := s.newState(w)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, s.oauth.AuthorizationURL(state), http.StatusFound)
}

func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	if !s.validateState(r, r.URL.Query().Get("state")) {
		http.Error(w, "invalid sign-in state", http.StatusBadRequest)
		return
	}
	if problem := r.URL.Query().Get("error"); problem != "" {
		http.Error(w, "Discord sign-in was declined: "+problem, http.StatusUnauthorized)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing authorization code", http.StatusBadRequest)
		return
	}
	identity, err := s.oauth.Exchange(r.Context(), code)
	if err != nil {
		http.Error(w, "Discord sign-in failed", http.StatusBadGateway)
		return
	}
	member, err := s.membership.IsMember(r.Context(), s.cfg.DiscordGuildID, identity.ID)
	if err != nil {
		http.Error(w, "could not verify guild membership", http.StatusServiceUnavailable)
		return
	}
	if !member || !s.cfg.IsAdmin(identity.ID) {
		http.Error(w, "not authorized for administration", http.StatusForbidden)
		return
	}
	if err := s.putSession(w, identity.ID); err != nil {
		http.Error(w, "could not create session", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, s.cookie(stateCookieName, "", -time.Hour, true))
	http.Redirect(w, r, "/admin", http.StatusFound)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	current, err := s.currentSession(r)
	if err != nil || !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	s.clearSession(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current, err := s.currentSession(r)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		// Both allowlist and authoritative Discord membership are evaluated for
		// every request, so removals take effect without waiting for expiry.
		if !s.cfg.IsAdmin(current.UserID) {
			http.Error(w, "administrator access revoked", http.StatusForbidden)
			return
		}
		member, err := s.membership.IsMember(r.Context(), s.cfg.DiscordGuildID, current.UserID)
		if err != nil {
			http.Error(w, "could not verify guild membership", http.StatusServiceUnavailable)
			return
		}
		if !member {
			http.Error(w, "guild membership required", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, current)))
	})
}

type userKey struct{}

func sessionFrom(r *http.Request) session { return r.Context().Value(userKey{}).(session) }

func (s *Server) dashboardPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "DDbM admin")
	p.Notice = strings.TrimSpace(r.URL.Query().Get("notice"))
	s.render(w, s.dashboard, "dashboard", p)
}

func (s *Server) adjustEconomy(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	amount, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("amount")), 10, 64)
	if err != nil || amount == 0 {
		s.renderDashboardError(w, r, "Amount must be a non-zero integer.")
		return
	}
	userID, reason := strings.TrimSpace(r.PostFormValue("user_id")), strings.TrimSpace(r.PostFormValue("reason"))
	if userID == "" || reason == "" || len(reason) > 240 {
		s.renderDashboardError(w, r, "A user ID and a reason of at most 240 characters are required.")
		return
	}
	if err := s.economy.AdjustBalance(r.Context(), userID, amount, reason, current.UserID); err != nil {
		http.Error(w, "could not record economy adjustment", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin?notice=Economy+adjustment+recorded", http.StatusSeeOther)
}

func (s *Server) renderDashboardError(w http.ResponseWriter, r *http.Request, failure string) {
	p := s.newPage(r, "DDbM admin")
	p.Error = failure
	s.render(w, s.dashboard, "dashboard", p)
}

func (s *Server) marketList(w http.ResponseWriter, r *http.Request) {
	markets, err := s.markets.ListMarkets(r.Context())
	p := s.newPage(r, "Markets")
	p.Markets = markets
	if err != nil {
		p.Error = "Markets are temporarily unavailable."
	}
	s.render(w, s.list, "markets", p)
}

func (s *Server) recoverMarket(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	matchID, reason := strings.TrimSpace(r.PostFormValue("match_id")), strings.TrimSpace(r.PostFormValue("reason"))
	if matchID == "" || reason == "" || len(reason) > 240 {
		http.Error(w, "match ID and reason are required", http.StatusBadRequest)
		return
	}
	if err := s.markets.RecoverMarket(r.Context(), matchID, reason, current.UserID); err != nil {
		http.Error(w, "could not recover market", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin?notice=Market+recovery+requested", http.StatusSeeOther)
}

func (s *Server) riotList(w http.ResponseWriter, r *http.Request) {
	s.renderRiot(w, r, "", strings.TrimSpace(r.URL.Query().Get("notice")))
}

func (s *Server) renderRiot(w http.ResponseWriter, r *http.Request, failure, notice string) {
	accounts, err := s.riot.ListAccounts(r.Context())
	p := s.newPage(r, "League")
	p.RiotAccounts, p.Platforms, p.Error, p.Notice = accounts, riot.Platforms(), failure, notice
	if err != nil && failure == "" {
		p.Error = "League accounts are temporarily unavailable."
	}
	s.render(w, s.riotPage, "riot", p)
}

func (s *Server) linkRiotAccount(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	userID := strings.TrimSpace(r.PostFormValue("discord_user_id"))
	riotID := strings.TrimSpace(r.PostFormValue("riot_id"))
	platform := strings.TrimSpace(r.PostFormValue("platform"))
	if userID == "" || riotID == "" || platform == "" {
		s.renderRiot(w, r, "A Discord user ID, a Riot ID, and a platform are all required.", "")
		return
	}
	if err := s.riot.LinkAccount(r.Context(), userID, riotID, platform, current.UserID); err != nil {
		s.renderRiot(w, r, "Could not link that account: "+err.Error(), "")
		return
	}
	http.Redirect(w, r, "/admin/riot?notice=League+account+linked", http.StatusSeeOther)
}

func (s *Server) setRiotWatch(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	puuid := strings.TrimSpace(r.PostFormValue("puuid"))
	if puuid == "" {
		http.Error(w, "puuid is required", http.StatusBadRequest)
		return
	}
	watch := r.PostFormValue("watch") == "1"
	if err := s.riot.SetAutoWatch(r.Context(), puuid, watch, current.UserID); err != nil {
		http.Error(w, "could not change the watch setting", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/riot?notice=Watch+setting+updated", http.StatusSeeOther)
}

func (s *Server) unlinkRiotAccount(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	puuid := strings.TrimSpace(r.PostFormValue("puuid"))
	if puuid == "" {
		http.Error(w, "puuid is required", http.StatusBadRequest)
		return
	}
	if err := s.riot.UnlinkAccount(r.Context(), puuid, current.UserID); err != nil {
		http.Error(w, "could not unlink that account", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/riot?notice=League+account+unlinked", http.StatusSeeOther)
}

func (s *Server) roleMenuList(w http.ResponseWriter, r *http.Request) {
	s.renderRoles(w, r, "", strings.TrimSpace(r.URL.Query().Get("notice")))
}

func (s *Server) renderRoles(w http.ResponseWriter, r *http.Request, failure, notice string) {
	p := s.newPage(r, "Role menus")
	p.Error, p.Notice = failure, notice
	menus, err := s.roleMenus.ListMenus(r.Context())
	if err != nil && p.Error == "" {
		p.Error = "Role menus are temporarily unavailable."
	}
	p.RoleMenus = menus
	// A Discord outage must not make the page unusable: the role picker simply
	// falls back to a free-text role ID.
	if roles, err := s.roleMenus.AvailableRoles(r.Context()); err == nil {
		p.GuildRoles = roles
	}
	s.render(w, s.rolesPage, "roles", p)
}

func (s *Server) createRoleMenu(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	channelID := strings.TrimSpace(r.PostFormValue("channel_id"))
	title := strings.TrimSpace(r.PostFormValue("title"))
	if channelID == "" || title == "" {
		s.renderRoles(w, r, "A channel ID and a title are required.", "")
		return
	}
	_, err := s.roleMenus.CreateMenu(r.Context(), channelID, title, strings.TrimSpace(r.PostFormValue("description")), current.UserID)
	if err != nil {
		s.renderRoles(w, r, "Could not create that menu: "+err.Error(), "")
		return
	}
	http.Redirect(w, r, "/admin/roles?notice=Role+menu+created", http.StatusSeeOther)
}

func (s *Server) deleteRoleMenu(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	menuID := strings.TrimSpace(r.PostFormValue("menu_id"))
	if menuID == "" {
		http.Error(w, "menu_id is required", http.StatusBadRequest)
		return
	}
	if err := s.roleMenus.DeleteMenu(r.Context(), menuID, current.UserID); err != nil {
		s.renderRoles(w, r, "Could not delete that menu: "+err.Error(), "")
		return
	}
	http.Redirect(w, r, "/admin/roles?notice=Role+menu+deleted", http.StatusSeeOther)
}

func (s *Server) publishRoleMenu(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	menuID := strings.TrimSpace(r.PostFormValue("menu_id"))
	if menuID == "" {
		http.Error(w, "menu_id is required", http.StatusBadRequest)
		return
	}
	if err := s.roleMenus.PublishMenu(r.Context(), menuID, current.UserID); err != nil {
		s.renderRoles(w, r, "Could not post that menu: "+err.Error(), "")
		return
	}
	http.Redirect(w, r, "/admin/roles?notice=Role+menu+posted", http.StatusSeeOther)
}

func (s *Server) addRoleMenuOption(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	menuID := strings.TrimSpace(r.PostFormValue("menu_id"))
	roleID := strings.TrimSpace(r.PostFormValue("role_id"))
	label := strings.TrimSpace(r.PostFormValue("label"))
	if menuID == "" || roleID == "" || label == "" {
		s.renderRoles(w, r, "A menu, a role, and a label are required.", "")
		return
	}
	err := s.roleMenus.AddOption(r.Context(), menuID, roleID, label, strings.TrimSpace(r.PostFormValue("emoji")), current.UserID)
	if err != nil {
		s.renderRoles(w, r, "Could not add that role: "+err.Error(), "")
		return
	}
	http.Redirect(w, r, "/admin/roles?notice=Role+added", http.StatusSeeOther)
}

func (s *Server) removeRoleMenuOption(w http.ResponseWriter, r *http.Request) {
	current := sessionFrom(r)
	if !validCSRF(r, current) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	menuID := strings.TrimSpace(r.PostFormValue("menu_id"))
	optionID, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("option_id")), 10, 64)
	if menuID == "" || err != nil {
		http.Error(w, "menu_id and a numeric option_id are required", http.StatusBadRequest)
		return
	}
	if err := s.roleMenus.RemoveOption(r.Context(), menuID, optionID, current.UserID); err != nil {
		s.renderRoles(w, r, "Could not remove that role: "+err.Error(), "")
		return
	}
	http.Redirect(w, r, "/admin/roles?notice=Role+removed", http.StatusSeeOther)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	dbErr := s.schema.CheckSchema(ctx)
	status := "unknown"
	if s.discordStatus != nil {
		if v, err := s.discordStatus.DiscordStatus(ctx); err == nil && v != "" {
			status = v
		} else if err != nil {
			status = "unavailable"
		}
	}
	code := http.StatusOK
	db := "ok"
	if dbErr != nil {
		code, db = http.StatusServiceUnavailable, "failed"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": map[bool]string{true: "ok", false: "degraded"}[dbErr == nil], "database_schema": db, "discord": status})
}

func (s *Server) render(w http.ResponseWriter, tmpl *template.Template, name string, p page) {
	if p.Notice == "" {
		p.Notice = ""
	}
	if err := tmpl.ExecuteTemplate(w, name, p); err != nil {
		http.Error(w, "template rendering failed", http.StatusInternalServerError)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'")
		next.ServeHTTP(w, r)
	})
}
