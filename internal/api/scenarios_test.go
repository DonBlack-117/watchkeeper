package api

// Behaviour scenarios written before the 2026-12-21 audit, in given/when/then
// form, so a fix that breaks a main flow fails here.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/DonBlack-117/watchkeeper/internal/check"
)

func TestGivenTokenAuth_WhenWrongBearer_ThenUnauthorizedWithChallenge(t *testing.T) {
	// Given a server protected by an API token
	h := newServerWith(newMem(), Options{Token: strings.Repeat("a", 32)})
	// When a client sends a different token
	rec := send(h, "GET", "/api/v1/checks", "", map[string]string{"Authorization": "Bearer " + strings.Repeat("b", 32)})
	// Then it gets 401 and the Bearer challenge
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("got %d %v", rec.Code, rec.Header())
	}
}

func TestGivenACheck_WhenAnonymousDeletes_ThenItStays(t *testing.T) {
	// Given a login-protected server with one check
	m := newMem()
	withUser(t, m, "diego", "correct horse battery")
	h := newServerWith(m, Options{RequireLogin: true})
	m.checks[1] = check.Check{ID: 1, Name: "api", Kind: check.KindHTTP, Target: "https://api.example.com"}
	// When someone without a session deletes it
	rec := send(h, "DELETE", "/api/v1/checks/1", "", map[string]string{"Origin": origin})
	// Then the request is refused and the check is still there
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("delete without session: %d", rec.Code)
	}
	if _, ok := m.checks[1]; !ok {
		t.Fatal("check was deleted")
	}
}

func TestGivenLogin_WhenCookieIsOversized_ThenNoSessionLookup(t *testing.T) {
	// Given a login-protected server
	m := newMem()
	h := newServerWith(m, Options{RequireLogin: true})
	// When the cookie is longer than any real token
	big := &http.Cookie{Name: sessionCookieHTTP, Value: strings.Repeat("x", 101)}
	rec := send(h, "GET", "/api/v1/checks", "", nil, big)
	// Then it is treated as anonymous
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("oversized cookie: %d", rec.Code)
	}
}

func TestGivenAUser_WhenPasswordOver72Bytes_ThenRejectedNotTruncated(t *testing.T) {
	// Given a user whose password is exactly 72 bytes
	m := newMem()
	pw := strings.Repeat("p", 72)
	withUser(t, m, "diego", pw)
	h := newServerWith(m, Options{RequireLogin: true})
	headers := map[string]string{"Origin": origin}
	// When the login sends those 72 bytes plus one more
	rec := send(h, "POST", "/api/v1/auth/login", `{"username":"diego","password":"`+pw+`x"}`, headers)
	// Then bcrypt's silent truncation does not let it in
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("73-byte password: %d", rec.Code)
	}
	if _, err := HashPassword(pw + "x"); err == nil {
		t.Fatal("HashPassword must refuse more than 72 bytes")
	}
}

func TestGivenFailingCheck_WhenAnonymousReadsStatus_ThenNoErrorsOrTargets(t *testing.T) {
	// Given a check whose last result failed with an internal error message
	m := newMem()
	h := newServer(m)
	do(t, h, "POST", "/api/v1/checks", validBody)
	m.results[1] = []check.Result{{ID: 1, CheckID: 1, OK: false, Error: "dial tcp 10.0.0.5:443: refused", TotalMS: 42}}
	// When anyone reads the public status
	rec := send(h, "GET", "/api/v1/status", "", nil)
	// Then it shows names and states only
	body := rec.Body.String()
	for _, leak := range []string{"10.0.0.5", "api.btc-bot.dev", `"error"`, "totalMs"} {
		if strings.Contains(body, leak) {
			t.Errorf("public status leaks %q: %s", leak, body)
		}
	}
}

func TestGivenSession_WhenLoggingOutCrossSite_ThenSessionSurvives(t *testing.T) {
	// Given a logged-in user
	m := newMem()
	withUser(t, m, "diego", "correct horse battery")
	h := newServerWith(m, Options{RequireLogin: true})
	c := sessionFrom(t, send(h, "POST", "/api/v1/auth/login",
		`{"username":"diego","password":"correct horse battery"}`, map[string]string{"Origin": origin}))
	// When another site posts to logout with the cookie
	rec := send(h, "POST", "/api/v1/auth/logout", "", map[string]string{"Origin": "https://evil.example"}, c)
	// Then it is refused and the session still works
	if rec.Code != http.StatusForbidden || len(m.sessions) != 1 {
		t.Fatalf("cross-site logout: %d, sessions %d", rec.Code, len(m.sessions))
	}
}
