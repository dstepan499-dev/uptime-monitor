package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
	"golang.org/x/crypto/bcrypt"
)

type memoryAuth struct {
	sessions    map[string]*repository.Identity
	password    string
	registered  bool
	imported    bool
	registerErr error
}

func (m *memoryAuth) ResolveSession(_ context.Context, h string) (*repository.Identity, error) {
	return m.sessions[h], nil
}
func (m *memoryAuth) CreateGuest(_ context.Context, h string) (*repository.Identity, error) {
	i := &repository.Identity{ID: int64(len(m.sessions) + 1), Guest: true}
	m.sessions[h] = i
	return i, nil
}
func (m *memoryAuth) Credentials(_ context.Context, email string) (int64, string, error) {
	if email != "user@example.com" {
		return 0, "", sql.ErrNoRows
	}
	return 99, m.password, nil
}
func (m *memoryAuth) Register(_ context.Context, id int64, email, password, h string) error {
	if m.registerErr != nil {
		return m.registerErr
	}
	m.registered = true
	m.password = password
	for key, i := range m.sessions {
		if i.ID == id {
			delete(m.sessions, key)
		}
	}
	m.sessions[h] = &repository.Identity{ID: id, Email: email}
	return nil
}
func (m *memoryAuth) LoginSession(_ context.Context, id int64, old, newHash, transfer string) error {
	m.sessions[transfer] = m.sessions[old]
	delete(m.sessions, old)
	m.sessions[newHash] = &repository.Identity{ID: id, Email: "user@example.com"}
	return nil
}
func (m *memoryAuth) Logout(_ context.Context, h string) error { delete(m.sessions, h); return nil }
func (m *memoryAuth) ImportGuest(_ context.Context, _ int64, h string) error {
	if m.sessions[h] == nil {
		return sql.ErrNoRows
	}
	m.imported = true
	delete(m.sessions, h)
	return nil
}

func authCall(h http.Handler, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("X-Requested-With", "UptimeMonitor")
	r.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func responseCookie(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("missing cookie %s: %s", name, w.Body)
	return nil
}
func TestRegistrationErrors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		err           error
		status        int
		message, code string
	}{
		{"duplicate", repository.ErrEmailExists, 409, "An account with this email already exists. Please sign in.", "email_exists"},
		{"database", errors.New("private connection detail"), 500, "Could not create account. Please try again later.", ""},
		{"expired", sql.ErrNoRows, 409, "Session changed or expired; reload the page", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &memoryAuth{sessions: map[string]*repository.Identity{}, registerErr: tc.err}
			h := NewAuth(m, false).Handler(http.NotFoundHandler())
			cookie := responseCookie(t, authCall(h, "GET", "/api/v1/auth/me", ""), sessionCookie)
			w := authCall(h, "POST", "/api/v1/auth/register", `{"email":"user@example.com","password":"long-test-password"}`, cookie)
			var result map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.status || result["error"] != tc.message || result["code"] != tc.code {
				t.Fatal(w.Code, w.Body)
			}
			if strings.Contains(w.Body.String(), "private connection detail") || m.registered {
				t.Fatal("failed registration leaked or mutated state")
			}
			if len(w.Result().Cookies()) != 0 {
				t.Fatal("failed registration rotated cookie")
			}
		})
	}
}

func TestGuestRegistrationAndLogout(t *testing.T) {
	m := &memoryAuth{sessions: map[string]*repository.Identity{}}
	a := NewAuth(m, true)
	h := a.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := r.Context().Value(identityKey{}).(*repository.Identity)
		if i.ID == 0 {
			t.Fatal("missing identity")
		}
		w.WriteHeader(204)
	}))
	w := authCall(h, "GET", "/api/v1/auth/me", "")
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	c := responseCookie(t, w, sessionCookie)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 7*86400 {
		t.Fatal("unsafe guest cookie")
	}
	w = authCall(h, "POST", "/api/v1/auth/register", `{"email":" USER@example.com ","password":"long-test-password"}`, c)
	if w.Code != 200 || !m.registered {
		t.Fatal(w.Code, w.Body)
	}
	newCookie := responseCookie(t, w, sessionCookie)
	if newCookie.Value == c.Value || newCookie.MaxAge != 30*86400 {
		t.Fatal("session not rotated")
	}
	if bcrypt.CompareHashAndPassword([]byte(m.password), []byte("long-test-password")) != nil {
		t.Fatal("password not hashed")
	}
	if m.sessions[tokenHash(c.Value)] != nil {
		t.Fatal("old token remains usable")
	}
	w = authCall(h, "GET", "/api/v1/auth/me", "", newCookie)
	var state struct {
		User repository.Identity `json:"user"`
	}
	json.Unmarshal(w.Body.Bytes(), &state)
	if state.User.Guest || state.User.Email != "user@example.com" {
		t.Fatal(w.Body)
	}
	w = authCall(h, "POST", "/api/v1/auth/logout", "{}", newCookie)
	if w.Code != 200 || m.sessions[tokenHash(newCookie.Value)] != nil {
		t.Fatal("logout failed")
	}
	w = authCall(h, "GET", "/api/v1/auth/me", "", newCookie)
	if w.Code != 401 || responseCookie(t, w, sessionCookie).MaxAge != -1 {
		t.Fatal("stale session accepted")
	}
}
func TestLoginAndExplicitImport(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("long-test-password"), bcrypt.MinCost)
	m := &memoryAuth{sessions: map[string]*repository.Identity{}, password: string(hash)}
	h := NewAuth(m, false).Handler(http.NotFoundHandler())
	c := responseCookie(t, authCall(h, "GET", "/api/v1/auth/me", ""), sessionCookie)
	for _, body := range []string{`{"email":"user@example.com","password":"wrong-password"}`, `{"email":"absent@example.com","password":"long-test-password"}`} {
		w := authCall(h, "POST", "/api/v1/auth/login", body, c)
		if w.Code != 401 || !strings.Contains(w.Body.String(), "Invalid email or password") {
			t.Fatal(w.Code, w.Body)
		}
	}
	w := authCall(h, "POST", "/api/v1/auth/login", `{"email":"user@example.com","password":"long-test-password"}`, c)
	if w.Code != 200 || m.imported {
		t.Fatal(w.Code, w.Body)
	}
	account := responseCookie(t, w, sessionCookie)
	transfer := responseCookie(t, w, importCookie)
	if transfer.Value == c.Value || m.sessions[tokenHash(c.Value)] != nil {
		t.Fatal("guest session not rotated")
	}
	w = authCall(h, "POST", "/api/v1/auth/import", "{}", account, transfer)
	if w.Code != 200 || !m.imported {
		t.Fatal(w.Code, w.Body)
	}
	w = authCall(h, "POST", "/api/v1/auth/import", "{}", account, transfer)
	if w.Code != 409 {
		t.Fatal("import replay accepted")
	}
}
func TestAuthRequestValidation(t *testing.T) {
	m := &memoryAuth{sessions: map[string]*repository.Identity{}}
	h := NewAuth(m, false).Handler(http.NotFoundHandler())
	c := responseCookie(t, authCall(h, "GET", "/api/v1/auth/me", ""), sessionCookie)
	for _, body := range []string{`{}`, `{"email":"bad","password":"long-test-password"}`, `{"email":"user@example.com","password":"short"}`, `{"email":"user@example.com","password":"long-test-password","user_id":7}`, `{"email":"user@example.com","password":"long-test-password"}{}`} {
		w := authCall(h, "POST", "/api/v1/auth/register", body, c)
		if w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	for _, origin := range []string{"https://evil.example", "null"} {
		r := httptest.NewRequest("POST", "/api/v1/auth/logout", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Requested-With", "UptimeMonitor")
		r.AddCookie(c)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("cross-origin request accepted")
		}
	}
	w := authCall(h, "POST", "/api/v1/auth/register", `{}`)
	if w.Code != 401 {
		t.Fatal("anonymous mutation accepted")
	}
}
func TestBudgetAndTokens(t *testing.T) {
	var b budget
	if !b.allow("one", 1) || b.allow("one", 1) || !b.allow("two", 1) {
		t.Fatal("rate budget")
	}
	b.entries["one"] = rateEntry{count: 100, until: time.Now().Add(-time.Second)}
	if !b.allow("one", 1) {
		t.Fatal("budget did not reset")
	}
	a, _ := token()
	c, _ := token()
	if len(a) != 64 || a == c || a == tokenHash(a) {
		t.Fatal("unsafe tokens")
	}
}

func TestForeignWebsiteSubresources(t *testing.T) {
	repo := &foreignRepo{}
	s := &Server{repo: repo}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	for _, path := range []string{"", "/logs", "/check", "/monitoring"} {
		for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(method, "/api/v1/websites/7"+path, nil)
			mux.ServeHTTP(w, r)
			if w.Code != 404 {
				t.Fatal(method, path, w.Code)
			}
		}
	}
}

type foreignRepo struct{ websiteRepository }

func (*foreignRepo) GetWebsiteByID(context.Context, int) (*repository.Website, error) {
	return nil, nil
}
