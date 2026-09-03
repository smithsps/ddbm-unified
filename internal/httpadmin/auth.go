package httpadmin

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	sessionCookieName = "ddbm_admin_session"
	stateCookieName   = "ddbm_admin_oauth_state"
	stateTTL          = 10 * time.Minute
)

type session struct {
	UserID string `json:"u"`
	CSRF   string `json:"c"`
	Expiry int64  `json:"e"`
}

// sessionCodec creates authenticated (not merely encoded) session values. No
// credentials or raw OAuth access tokens are placed in browser cookies.
type sessionCodec struct{ key []byte }

func (c sessionCodec) encode(s session) (string, error) {
	payload, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	p := base64.RawURLEncoding.EncodeToString(payload)
	return p + "." + c.mac(p), nil
}

func (c sessionCodec) decode(raw string, now time.Time) (session, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 2 || !constantEqual(c.mac(parts[0]), parts[1]) {
		return session{}, errors.New("invalid session signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return session{}, errors.New("invalid session encoding")
	}
	var s session
	if err := json.Unmarshal(payload, &s); err != nil || s.UserID == "" || s.CSRF == "" || s.Expiry < now.Unix() {
		return session{}, errors.New("expired or invalid session")
	}
	return s, nil
}

func (c sessionCodec) mac(value string) string {
	h := hmac.New(sha256.New, c.key)
	_, _ = h.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func constantEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func randomToken(bytes int) (string, error) {
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Server) newState(w http.ResponseWriter) (string, error) {
	nonce, err := randomToken(32)
	if err != nil {
		return "", err
	}
	expires := s.clock.Now().Add(stateTTL).Unix()
	payload := fmt.Sprintf("%s.%d", nonce, expires)
	state := payload + "." + s.codec.mac(payload)
	http.SetCookie(w, s.cookie(stateCookieName, nonce, stateTTL, true))
	return state, nil
}

func (s *Server) validateState(r *http.Request, state string) bool {
	parts := strings.Split(state, ".")
	if len(parts) != 3 {
		return false
	}
	payload := strings.Join(parts[:2], ".")
	if !constantEqual(s.codec.mac(payload), parts[2]) {
		return false
	}
	var expires int64
	if _, err := fmt.Sscan(parts[1], &expires); err != nil || expires < s.clock.Now().Unix() {
		return false
	}
	cookie, err := r.Cookie(stateCookieName)
	return err == nil && constantEqual(cookie.Value, parts[0])
}

func (s *Server) putSession(w http.ResponseWriter, userID string) error {
	csrf, err := randomToken(32)
	if err != nil {
		return err
	}
	raw, err := s.codec.encode(session{UserID: userID, CSRF: csrf, Expiry: s.clock.Now().Add(s.cfg.SessionTTL).Unix()})
	if err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(sessionCookieName, raw, s.cfg.SessionTTL, true))
	return nil
}

func (s *Server) clearSession(w http.ResponseWriter) {
	cookie := s.cookie(sessionCookieName, "", -time.Hour, true)
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
}

func (s *Server) cookie(name, value string, lifetime time.Duration, httpOnly bool) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(lifetime.Seconds()), Expires: s.clock.Now().Add(lifetime), HttpOnly: httpOnly, Secure: s.cookieSecure, SameSite: http.SameSiteLaxMode}
}

func (s *Server) currentSession(r *http.Request) (session, error) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return session{}, err
	}
	return s.codec.decode(c.Value, s.clock.Now())
}

func validCSRF(r *http.Request, current session) bool {
	return constantEqual(r.PostFormValue("csrf"), current.CSRF)
}
