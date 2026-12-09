package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alexlm78/compte/internal/auth"
	"github.com/alexlm78/compte/internal/db"
	"github.com/alexlm78/compte/internal/store"
	"github.com/alexlm78/compte/migrations"
)

const testEmail, testPass = "tester@example.com", "test-pass-123"

func newTestServer(t *testing.T) http.Handler { return newTestServerWith(t, Options{}) }

func newTestServerWith(t *testing.T, opts Options) http.Handler {
	t.Helper()
	d, err := db.Open(":memory:", migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	h, _ := auth.HashPassword(testPass)
	if _, err := d.Exec(`INSERT INTO users (email, password_hash) VALUES (?,?)`, testEmail, h); err != nil {
		t.Fatal(err)
	}
	return New(store.New(d), opts)
}

func do(h http.Handler, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" || method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func login(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	rec := do(h, "POST", "/api/login", `{"email":"`+testEmail+`","password":"`+testPass+`"}`)
	if rec.Code != 200 {
		t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie flags: %+v", c)
			}
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestAPIRequiresAuth(t *testing.T) {
	h := newTestServer(t)
	for _, p := range []string{"/api/accounts", "/api/me", "/api/currencies", "/api/reminders"} {
		if rec := do(h, "GET", p, ""); rec.Code != 401 {
			t.Fatalf("GET %s = %d, want 401", p, rec.Code)
		}
	}
	if rec := do(h, "GET", "/healthz", ""); rec.Code != 200 {
		t.Fatalf("healthz = %d", rec.Code)
	}
	if rec := do(h, "GET", "/login.html", ""); rec.Code != 200 {
		t.Fatalf("login page = %d", rec.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	h := newTestServer(t)
	c := login(t, h)
	if rec := do(h, "GET", "/api/me", "", c); rec.Code != 200 || !strings.Contains(rec.Body.String(), testEmail) {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "GET", "/api/accounts", "", c); rec.Code != 200 {
		t.Fatalf("accounts = %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/logout", "{}", c); rec.Code != 200 {
		t.Fatalf("logout = %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/me", "", c); rec.Code != 401 {
		t.Fatalf("session should be revoked, got %d", rec.Code)
	}
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	h := newTestServer(t)
	for _, body := range []string{
		`{"email":"` + testEmail + `","password":"wrong"}`,
		`{"email":"nobody@example.com","password":"x"}`,
	} {
		rec := do(h, "POST", "/api/login", body)
		if rec.Code != 401 || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("bad login = %d", rec.Code)
		}
	}
}

func TestLoginThrottle(t *testing.T) {
	h := newTestServer(t)
	for i := 0; i < 5; i++ {
		do(h, "POST", "/api/login", `{"email":"`+testEmail+`","password":"bad"}`)
	}
	// Even the correct password is refused while blocked.
	rec := do(h, "POST", "/api/login", `{"email":"`+testEmail+`","password":"`+testPass+`"}`)
	if rec.Code != 429 {
		t.Fatalf("expected 429, got %d", rec.Code)
	}
}

func TestCSRFGuard(t *testing.T) {
	h := newTestServer(t)
	c := login(t, h)

	req := httptest.NewRequest("POST", "/api/accounts", strings.NewReader(`{"name":"x","currency_code":"USD"}`))
	req.Header.Set("Content-Type", "text/plain")
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 415 {
		t.Fatalf("non-JSON POST = %d, want 415", rec.Code)
	}

	req = httptest.NewRequest("POST", "/api/accounts", strings.NewReader(`{"name":"x","currency_code":"USD"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross-origin POST = %d, want 403", rec.Code)
	}
}

func TestChangePassword(t *testing.T) {
	h := newTestServer(t)
	c1 := login(t, h)
	c2 := login(t, h) // a second session that must be revoked

	change := func(cur, next string) *httptest.ResponseRecorder {
		return do(h, "POST", "/api/password", `{"current_password":"`+cur+`","new_password":"`+next+`"}`, c1)
	}
	if rec := change("wrong-current", "a-brand-new-pass-1"); rec.Code != 403 {
		t.Fatalf("wrong current = %d, want 403", rec.Code)
	}
	for name, next := range map[string]string{"short": "short1", "same": testPass, "email": testEmail} {
		if rec := change(testPass, next); rec.Code != 400 {
			t.Fatalf("%s: got %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	const newPass = "a-brand-new-pass-1"
	if rec := change(testPass, newPass); rec.Code != 200 {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}

	// Current session survives, other sessions are revoked.
	if rec := do(h, "GET", "/api/me", "", c1); rec.Code != 200 {
		t.Fatalf("current session = %d, want 200", rec.Code)
	}
	if rec := do(h, "GET", "/api/me", "", c2); rec.Code != 401 {
		t.Fatalf("other session = %d, want 401", rec.Code)
	}
	// Old password is dead, new one works.
	if rec := do(h, "POST", "/api/login", `{"email":"`+testEmail+`","password":"`+testPass+`"}`); rec.Code != 401 {
		t.Fatalf("old password login = %d, want 401", rec.Code)
	}
	if rec := do(h, "POST", "/api/login", `{"email":"`+testEmail+`","password":"`+newPass+`"}`); rec.Code != 200 {
		t.Fatalf("new password login = %d, want 200", rec.Code)
	}
}

func TestChangePasswordRequiresAuthAndThrottles(t *testing.T) {
	h := newTestServer(t)
	if rec := do(h, "POST", "/api/password", `{"current_password":"x","new_password":"yyyyyyyyyyyy"}`); rec.Code != 401 {
		t.Fatalf("unauthenticated = %d, want 401", rec.Code)
	}
	c := login(t, h)
	for i := 0; i < 5; i++ {
		do(h, "POST", "/api/password", `{"current_password":"bad","new_password":"yyyyyyyyyyyy"}`, c)
	}
	rec := do(h, "POST", "/api/password", `{"current_password":"`+testPass+`","new_password":"another-good-pass"}`, c)
	if rec.Code != 429 {
		t.Fatalf("expected 429 after repeated failures, got %d", rec.Code)
	}
}

func TestSeededUserExists(t *testing.T) {
	d, err := db.Open(":memory:", migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := store.New(d).UserByEmail("alejandro@kreaker.dev")
	if err != nil || !strings.HasPrefix(u.PasswordHash, "$2") {
		t.Fatalf("seed user: %+v %v", u, err)
	}
}
