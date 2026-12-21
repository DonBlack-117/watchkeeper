package api

// Behaviour scenarios written before the 2026-12-21 audit, in given/when/then
// form, so a fix that breaks a main flow fails here.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestGivenNoAuthOnLoopback_WhenAnotherSitePosts_ThenForbidden(t *testing.T) {
	// Given a local server without token or login
	m := newMem()
	h := newServerWith(m, Options{LoopbackOnly: true})
	local := func(method, path, body string, header map[string]string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:8090"
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// When a web page on another origin sends a simple POST
	code := local("POST", "/api/v1/checks", validBody, map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain"})
	// Then it is refused and nothing is created
	if code != http.StatusForbidden || len(m.checks) != 0 {
		t.Fatalf("cross-site POST: %d, checks %d", code, len(m.checks))
	}
	// And curl (no Origin) and the dashboard itself still work
	if code := local("POST", "/api/v1/checks", validBody, nil); code != http.StatusCreated {
		t.Fatalf("curl POST: %d", code)
	}
	if code := local("GET", "/api/v1/checks", "", map[string]string{"Origin": "http://127.0.0.1:8090"}); code != http.StatusOK {
		t.Fatalf("dashboard GET: %d", code)
	}
}

func TestGivenNoAuthOnLoopback_WhenHostIsRebound_ThenForbidden(t *testing.T) {
	// Given a local server without token or login
	h := newServerWith(newMem(), Options{LoopbackOnly: true})
	// When a rebound DNS name reaches it with its own Host header
	rec := send(h, "GET", "/api/v1/checks", "", nil) // Host: example.com
	// Then the API refuses to answer
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rebound Host: %d", rec.Code)
	}
}

func TestGivenAlertsFailing_WhenSummaryRead_ThenItSaysSo(t *testing.T) {
	// Given Telegram rejected the last alert
	a := &fakeAlerts{channels: []string{"telegram"}, failing: true}
	h := newServerWith(newMem(), Options{Alerts: a})
	// When the dashboard reads the summary
	_, body := do(t, h, "GET", "/api/v1/summary", "")
	// Then it reports that alerts are failing
	if body["data"].(map[string]any)["alertsFailing"] != true {
		t.Fatalf("summary: %v", body["data"])
	}
}

func TestGivenOpenIncident_WhenPauseCannotCloseIt_ThenErrorAndRetryCloses(t *testing.T) {
	// Given a check with an open incident
	m := newMem()
	h := newServer(m)
	do(t, h, "POST", "/api/v1/checks", validBody)
	m.incidents = sampleIncidents()
	open := func() int { n, _ := m.CountOpenIncidents(context.Background()); return n }
	before := open()
	// When pausing it and the database fails to close the incident
	m.resolveErr = errors.New("db down")
	rec, _ := do(t, h, "PATCH", "/api/v1/checks/1", `{"enabled":false}`)
	// Then the client hears about it instead of a silent 200
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("pause with failed close: %d", rec.Code)
	}
	// And sending the same request again closes it
	m.resolveErr = nil
	if rec, _ := do(t, h, "PATCH", "/api/v1/checks/1", `{"enabled":false}`); rec.Code != http.StatusOK || open() != before-1 {
		t.Fatalf("retry: %d, open %d (was %d)", rec.Code, open(), before)
	}
}

func TestGivenIPv6Client_WhenRotatingWithinItsSlash64_ThenSameLoginLimit(t *testing.T) {
	// Given the login limit of 10 attempts per minute
	h := newServerWith(newMem(), Options{RequireLogin: true})
	last := 0
	// When one client sends 11 attempts, each from another address of its /64
	for i := range 11 {
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"a","password":"b"}`))
		req.RemoteAddr = fmt.Sprintf("[2001:db8:1:2::%x]:5000", i+1)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		last = rec.Code
	}
	// Then the eleventh is limited like a single address would be
	if last != http.StatusTooManyRequests {
		t.Fatalf("11th attempt from the same /64: %d", last)
	}
}

func TestGivenCheckLimit_WhenManyCreatesRace_ThenLimitHolds(t *testing.T) {
	// Given a limit of 3 checks
	m := newMem()
	h := newServerWith(m, Options{MaxChecks: 3})
	// When 20 creates arrive at the same time
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { send(h, "POST", "/api/v1/checks", validBody, nil) })
	}
	wg.Wait()
	// Then no more than 3 exist
	if n, _ := m.CountChecks(context.Background()); n != 3 {
		t.Fatalf("checks = %d, want 3", n)
	}
}
