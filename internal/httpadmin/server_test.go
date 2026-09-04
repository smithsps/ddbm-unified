package httpadmin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/app"
	"github.com/smithsps/ddbm-unified/internal/config"
)

type fakeOAuth struct{}

func (fakeOAuth) AuthorizationURL(state string) string {
	return "https://discord.test/authorize?state=" + url.QueryEscape(state)
}
func (fakeOAuth) Exchange(context.Context, string) (Identity, error) {
	return Identity{ID: "admin", Username: "Admin"}, nil
}

type fakeMembership struct {
	member bool
	err    error
	calls  int
}

func (f *fakeMembership) IsMember(context.Context, string, string) (bool, error) {
	f.calls++
	return f.member, f.err
}

type fakeEconomy struct {
	calls               int
	user, reason, actor string
	amount              int64
	err                 error
}

func (f *fakeEconomy) AdjustBalance(_ context.Context, user string, amount int64, reason, actor string) error {
	f.calls++
	f.user, f.amount, f.reason, f.actor = user, amount, reason, actor
	return f.err
}

type fakeMarkets struct {
	recovered string
	actor     string
	err       error
}

func (f *fakeMarkets) ListMarkets(context.Context) ([]app.MarketView, error) {
	return []app.MarketView{{ID: "m1", Status: "open", UpdatedAt: time.Unix(0, 0)}}, f.err
}
func (f *fakeMarkets) RecoverMarket(_ context.Context, id, _ string, actor string) error {
	f.recovered, f.actor = id, actor
	return f.err
}

type fakeSchema struct{ err error }

func (f fakeSchema) CheckSchema(context.Context) error { return f.err }

type fakeDiscordStatus struct {
	value string
	err   error
}

func (f fakeDiscordStatus) DiscordStatus(context.Context) (string, error) { return f.value, f.err }

type fakeClock struct{ now time.Time }

func (f *fakeClock) Now() time.Time { return f.now }

func TestHealthDatabaseFailureIsUnreadyAndDiscordInformational(t *testing.T) {
	s := newServer(t, Dependencies{Schema: fakeSchema{err: errors.New("no schema")}, DiscordStatus: fakeDiscordStatus{err: errors.New("offline")}})
	r := httptest.NewRecorder()
	s.Router().ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if r.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", r.Code)
	}
	if !strings.Contains(r.Body.String(), `"discord":"unavailable"`) {
		t.Fatalf("unexpected health body: %s", r.Body.String())
	}
}

func TestOAuthCallbackRequiresBoundStateAndMembership(t *testing.T) {
	membership := &fakeMembership{member: true}
	s := newServer(t, Dependencies{Membership: membership})
	router := s.Router()
	start := httptest.NewRecorder()
	router.ServeHTTP(start, httptest.NewRequest(http.MethodGet, "/auth/discord", nil))
	state := mustState(t, start.Header().Get("Location"))
	cookie := start.Result().Cookies()[0]
	callback := httptest.NewRequest(http.MethodGet, "/auth/discord/callback?code=ok&state="+url.QueryEscape(state), nil)
	callback.AddCookie(cookie)
	result := httptest.NewRecorder()
	router.ServeHTTP(result, callback)
	if result.Code != http.StatusFound || result.Header().Get("Location") != "/admin" {
		t.Fatalf("callback = %d %q", result.Code, result.Header().Get("Location"))
	}
	if membership.calls != 1 {
		t.Fatalf("membership calls = %d, want 1", membership.calls)
	}
	if len(result.Result().Cookies()) < 2 {
		t.Fatal("expected signed session cookie")
	}
}

func TestAdminChecksAllowlistAndMembershipOnEveryRequest(t *testing.T) {
	membership := &fakeMembership{member: false}
	s := newServer(t, Dependencies{Membership: membership})
	request := withSession(t, s, http.MethodGet, "/admin", nil)
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d", response.Code)
	}
	if membership.calls != 1 {
		t.Fatalf("membership calls = %d", membership.calls)
	}
}

func TestAdjustmentRequiresCSRFAndCallsEconomyInterface(t *testing.T) {
	economy := &fakeEconomy{}
	s := newServer(t, Dependencies{Economy: economy})
	bad := withSession(t, s, http.MethodPost, "/admin/economy/adjust", strings.NewReader("user_id=u&amount=20&reason=test"))
	bad.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badResponse := httptest.NewRecorder()
	s.Router().ServeHTTP(badResponse, bad)
	if badResponse.Code != http.StatusForbidden || economy.calls != 0 {
		t.Fatalf("bad CSRF status/calls = %d/%d", badResponse.Code, economy.calls)
	}

	current, err := s.currentSession(bad)
	if err != nil {
		t.Fatal(err)
	}
	good := httptest.NewRequest(http.MethodPost, "/admin/economy/adjust", strings.NewReader(url.Values{"user_id": {"u"}, "amount": {"20"}, "reason": {"test"}, "csrf": {current.CSRF}}.Encode()))
	for _, cookie := range bad.Cookies() {
		good.AddCookie(cookie)
	}
	good.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	goodResponse := httptest.NewRecorder()
	s.Router().ServeHTTP(goodResponse, good)
	if goodResponse.Code != http.StatusSeeOther || economy.calls != 1 {
		t.Fatalf("good status/calls = %d/%d", goodResponse.Code, economy.calls)
	}
	if economy.actor != "admin" || economy.amount != 20 {
		t.Fatalf("economy call = %#v", economy)
	}
}

func TestLogoutRejectsMissingCSRF(t *testing.T) {
	s := newServer(t, Dependencies{})
	request := withSession(t, s, http.MethodPost, "/auth/logout", strings.NewReader(""))
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestSessionExpiryUsesInjectedClock(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := newServer(t, Dependencies{Clock: clock})
	request := withSession(t, s, http.MethodGet, "/admin", nil)
	clock.now = clock.now.Add(2 * time.Hour)
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/login" {
		t.Fatalf("response = %d %q", response.Code, response.Header().Get("Location"))
	}
}

func newServer(t *testing.T, override Dependencies) *Server {
	t.Helper()
	deps := Dependencies{OAuth: fakeOAuth{}, Membership: &fakeMembership{member: true}, Economy: &fakeEconomy{}, Markets: &fakeMarkets{}, Schema: fakeSchema{}}
	if override.OAuth != nil {
		deps.OAuth = override.OAuth
	}
	if override.Membership != nil {
		deps.Membership = override.Membership
	}
	if override.Economy != nil {
		deps.Economy = override.Economy
	}
	if override.Markets != nil {
		deps.Markets = override.Markets
	}
	if override.Riot != nil {
		deps.Riot = override.Riot
	}
	if override.RoleMenus != nil {
		deps.RoleMenus = override.RoleMenus
	}
	if override.Schema != nil {
		deps.Schema = override.Schema
	}
	if override.DiscordStatus != nil {
		deps.DiscordStatus = override.DiscordStatus
	}
	if override.Clock != nil {
		deps.Clock = override.Clock
	}
	cfg := config.Config{HTTPAddr: ":0", PublicBaseURL: "http://127.0.0.1:8080", CookieSecure: false, DatabasePath: "file:test.db", DiscordBotToken: "bot", DiscordMarketChannelID: "market", DailyResetHour: 9, ReconcileInterval: time.Minute, OutboundTimeout: time.Second, SessionTTL: time.Hour, DiscordClientID: "client", DiscordClientSecret: "secret", DiscordGuildID: "guild", SessionSecret: "01234567890123456789012345678901", AdminUserIDs: map[string]struct{}{"admin": {}}}
	s, err := New(cfg, deps)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func withSession(t *testing.T, s *Server, method, target string, body io.Reader) *http.Request {
	t.Helper()
	recorder := httptest.NewRecorder()
	if err := s.putSession(recorder, "admin"); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(method, target, body)
	request.AddCookie(recorder.Result().Cookies()[0])
	return request
}

func mustState(t *testing.T, location string) string {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

type fakeRiotService struct {
	accounts []app.RiotAccountView
	linked   [4]string
	watched  string
	watch    bool
	unlinked string
	err      error
}

func (f *fakeRiotService) ListAccounts(context.Context) ([]app.RiotAccountView, error) {
	return f.accounts, nil
}
func (f *fakeRiotService) LinkAccount(_ context.Context, user, riotID, platform, actor string) error {
	f.linked = [4]string{user, riotID, platform, actor}
	return f.err
}
func (f *fakeRiotService) SetAutoWatch(_ context.Context, puuid string, watch bool, _ string) error {
	f.watched, f.watch = puuid, watch
	return nil
}
func (f *fakeRiotService) UnlinkAccount(_ context.Context, puuid, _ string) error {
	f.unlinked = puuid
	return nil
}

// League is hidden entirely when no Riot service is wired, which is what
// happens with no API key.
func TestLeaguePagesAreAbsentWithoutARiotService(t *testing.T) {
	s := newServer(t, Dependencies{})
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, withSession(t, s, http.MethodGet, "/admin/riot", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestLinkingARiotAccountRequiresCSRF(t *testing.T) {
	service := &fakeRiotService{}
	s := newServer(t, Dependencies{Riot: service})
	body := "discord_user_id=u1&riot_id=Name%23TAG&platform=NA1"
	request := withSession(t, s, http.MethodPost, "/admin/riot/link", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
	if service.linked[0] != "" {
		t.Fatal("an account was linked without a CSRF token")
	}

	current, err := s.currentSession(request)
	if err != nil {
		t.Fatal(err)
	}
	good := httptest.NewRequest(http.MethodPost, "/admin/riot/link", strings.NewReader(url.Values{
		"discord_user_id": {"u1"}, "riot_id": {"Name#TAG"}, "platform": {"NA1"}, "csrf": {current.CSRF},
	}.Encode()))
	for _, cookie := range request.Cookies() {
		good.AddCookie(cookie)
	}
	good.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	goodResponse := httptest.NewRecorder()
	s.Router().ServeHTTP(goodResponse, good)
	if goodResponse.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", goodResponse.Code)
	}
	if service.linked != [4]string{"u1", "Name#TAG", "NA1", "admin"} {
		t.Fatalf("linked with %v", service.linked)
	}
}

func TestRiotPageListsAccountsAndOffersTheOppositeWatchAction(t *testing.T) {
	service := &fakeRiotService{accounts: []app.RiotAccountView{
		{PUUID: "p1", DiscordUserID: "u1", DisplayName: "Alice", RiotID: "Alice#NA1", Platform: "NA1", AutoWatch: true, Status: "live"},
	}}
	s := newServer(t, Dependencies{Riot: service})
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, withSession(t, s, http.MethodGet, "/admin/riot", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	body := response.Body.String()
	for _, want := range []string{"Alice#NA1", "NA1", "live", "Stop watching"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page is missing %q", want)
		}
	}
}

// fakeRoleMenus records what the admin pages asked for.
type fakeRoleMenus struct {
	menus   []app.RoleMenuView
	roles   []app.GuildRoleView
	created []string
	added   []string
	removed []int64
	posted  []string
	deleted []string
	listErr error
	roleErr error
}

func (f *fakeRoleMenus) ListMenus(context.Context) ([]app.RoleMenuView, error) {
	return f.menus, f.listErr
}

func (f *fakeRoleMenus) AvailableRoles(context.Context) ([]app.GuildRoleView, error) {
	return f.roles, f.roleErr
}

func (f *fakeRoleMenus) CreateMenu(_ context.Context, channelID, title, _, _ string) (string, error) {
	f.created = append(f.created, channelID+"/"+title)
	return "m1", nil
}

func (f *fakeRoleMenus) DeleteMenu(_ context.Context, menuID, _ string) error {
	f.deleted = append(f.deleted, menuID)
	return nil
}

func (f *fakeRoleMenus) AddOption(_ context.Context, menuID, roleID, label, _, _ string) error {
	f.added = append(f.added, menuID+"/"+roleID+"/"+label)
	return nil
}

func (f *fakeRoleMenus) RemoveOption(_ context.Context, _ string, optionID int64, _ string) error {
	f.removed = append(f.removed, optionID)
	return nil
}

func (f *fakeRoleMenus) PublishMenu(_ context.Context, menuID, _ string) error {
	f.posted = append(f.posted, menuID)
	return nil
}

// Role menus are hidden entirely when no service is wired, the same way League
// is: the section depends on a Discord gateway this process may not have.
func TestRoleMenuPagesAreAbsentWithoutAService(t *testing.T) {
	s := newServer(t, Dependencies{})
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, withSession(t, s, http.MethodGet, "/admin/roles", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestTheRoleMenuPageShowsMenusAndTheirRoles(t *testing.T) {
	service := &fakeRoleMenus{
		menus: []app.RoleMenuView{{ID: "m1", ChannelID: "c1", Title: "Chat Areas", MessageID: "msg-1", Published: true,
			Options: []app.RoleMenuOptionView{{ID: 6, RoleID: "r1", RoleName: "Bakers", Label: "Bakers", Emoji: "\U0001F956"}}}},
		roles: []app.GuildRoleView{{ID: "r1", Name: "Bakers"}, {ID: "r2", Name: "Football"}},
	}
	s := newServer(t, Dependencies{RoleMenus: service})
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, withSession(t, s, http.MethodGet, "/admin/roles", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	body := response.Body.String()
	for _, want := range []string{"Chat Areas", "Bakers", "Football", "Refresh the message", "/admin/roles/options/add"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the role menu page is missing %q", want)
		}
	}
}

// The picker is decoration: a Discord outage must leave the page usable with a
// free-text role ID rather than failing.
func TestTheRoleMenuPageSurvivesADiscordOutage(t *testing.T) {
	service := &fakeRoleMenus{
		menus:   []app.RoleMenuView{{ID: "m1", ChannelID: "c1", Title: "Chat Areas"}},
		roleErr: errors.New("discord is offline"),
	}
	s := newServer(t, Dependencies{RoleMenus: service})
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, withSession(t, s, http.MethodGet, "/admin/roles", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !strings.Contains(response.Body.String(), `name="role_id" placeholder="Role ID"`) {
		t.Fatal("the page did not fall back to a free-text role ID")
	}
}

func TestAddingARoleToAMenuRequiresCSRF(t *testing.T) {
	service := &fakeRoleMenus{}
	s := newServer(t, Dependencies{RoleMenus: service})
	body := "menu_id=m1&role_id=r1&label=Bakers"
	request := withSession(t, s, http.MethodPost, "/admin/roles/options/add", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
	if len(service.added) != 0 {
		t.Fatal("a role was added without a CSRF token")
	}

	current, err := s.currentSession(request)
	if err != nil {
		t.Fatal(err)
	}
	good := httptest.NewRequest(http.MethodPost, "/admin/roles/options/add", strings.NewReader(url.Values{
		"menu_id": {"m1"}, "role_id": {"r1"}, "label": {"Bakers"}, "csrf": {current.CSRF},
	}.Encode()))
	for _, cookie := range request.Cookies() {
		good.AddCookie(cookie)
	}
	good.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	goodResponse := httptest.NewRecorder()
	s.Router().ServeHTTP(goodResponse, good)
	if goodResponse.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", goodResponse.Code)
	}
	if len(service.added) != 1 || service.added[0] != "m1/r1/Bakers" {
		t.Fatalf("added = %v", service.added)
	}
}

func TestPostingAMenuRequiresCSRF(t *testing.T) {
	service := &fakeRoleMenus{}
	s := newServer(t, Dependencies{RoleMenus: service})
	request := withSession(t, s, http.MethodPost, "/admin/roles/publish", strings.NewReader("menu_id=m1"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || len(service.posted) != 0 {
		t.Fatalf("status = %d, posted = %v", response.Code, service.posted)
	}
}
