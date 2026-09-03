package httpadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	discordAuthorizeURL = "https://discord.com/api/oauth2/authorize"
	discordTokenURL     = "https://discord.com/api/oauth2/token"
	discordMeURL        = "https://discord.com/api/users/@me"
)

// DiscordOAuth implements Discord OAuth 2.0's identify flow using only the
// standard library. httpClient should have a timeout set by the composition
// root; nil selects http.DefaultClient.
type DiscordOAuth struct {
	ClientID, ClientSecret, RedirectURL string
	HTTPClient                          *http.Client
}

func (o DiscordOAuth) AuthorizationURL(state string) string {
	q := url.Values{
		"client_id":     {o.ClientID},
		"redirect_uri":  {o.RedirectURL},
		"response_type": {"code"},
		"scope":         {"identify"},
		"state":         {state},
	}
	return discordAuthorizeURL + "?" + q.Encode()
}

func (o DiscordOAuth) Exchange(ctx context.Context, code string) (Identity, error) {
	form := url.Values{
		"client_id":     {o.ClientID},
		"client_secret": {o.ClientSecret},
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {o.RedirectURL},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, discordTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Identity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := o.client().Do(req)
	if err != nil {
		return Identity{}, fmt.Errorf("exchange Discord OAuth code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Identity{}, responseError("Discord token exchange", resp)
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token); err != nil {
		return Identity{}, fmt.Errorf("decode Discord token: %w", err)
	}
	if token.AccessToken == "" {
		return Identity{}, fmt.Errorf("Discord token response did not include access_token")
	}

	meReq, err := http.NewRequestWithContext(ctx, http.MethodGet, discordMeURL, nil)
	if err != nil {
		return Identity{}, err
	}
	meReq.Header.Set("Authorization", "Bearer "+token.AccessToken)
	me, err := o.client().Do(meReq)
	if err != nil {
		return Identity{}, fmt.Errorf("fetch Discord identity: %w", err)
	}
	defer me.Body.Close()
	if me.StatusCode != http.StatusOK {
		return Identity{}, responseError("Discord identity request", me)
	}
	var identity Identity
	if err := json.NewDecoder(io.LimitReader(me.Body, 1<<20)).Decode(&identity); err != nil {
		return Identity{}, fmt.Errorf("decode Discord identity: %w", err)
	}
	if identity.ID == "" {
		return Identity{}, fmt.Errorf("Discord identity response did not include id")
	}
	return identity, nil
}

func (o DiscordOAuth) client() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return http.DefaultClient
}

func responseError(action string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	return fmt.Errorf("%s returned HTTP %d: %s", action, resp.StatusCode, bytes.TrimSpace(body))
}
