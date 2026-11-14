package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "uptime_session"
const importCookie = "uptime_guest_import"

type identityKey struct{}

type authStore interface {
	ResolveSession(context.Context, string) (*repository.Identity, error)
	CreateGuest(context.Context, string) (*repository.Identity, error)
	Credentials(context.Context, string) (int64, string, error)
	Register(context.Context, int64, string, string, string) error
	LoginSession(context.Context, int64, string, string, string) error
	Logout(context.Context, string) error
	ImportGuest(context.Context, int64, string) error
}

type rateEntry struct {
	count int
	until time.Time
}
type budget struct {
	mu      sync.Mutex
	entries map[string]rateEntry
}

func (b *budget) allow(key string, limit int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.entries == nil {
		b.entries = make(map[string]rateEntry)
	}
	if len(b.entries) >= 10000 {
		for k, v := range b.entries {
			if now.After(v.until) {
				delete(b.entries, k)
			}
		}
		if len(b.entries) >= 10000 {
			return false
		}
	}
	v := b.entries[key]
	if now.After(v.until) {
		v = rateEntry{until: now.Add(time.Minute)}
	}
	v.count++
	b.entries[key] = v
	return v.count <= limit
}

type Auth struct {
	store                      authStore
	secure                     bool
	requests, attempts, guests budget
	passwordSlots              chan struct{}
	dummy                      []byte
}

func NewAuth(store authStore, secure bool) *Auth {
	dummy, _ := bcrypt.GenerateFromPassword([]byte("not-a-real-account-password"), bcrypt.DefaultCost)
	return &Auth{store: store, secure: secure, passwordSlots: make(chan struct{}, 4), dummy: dummy}
}
func token() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func tokenHash(raw string) string { h := sha256.Sum256([]byte(raw)); return hex.EncodeToString(h[:]) }
func cookieToken(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil || len(c.Value) != 64 {
		return ""
	}
	if _, err = hex.DecodeString(c.Value); err != nil {
		return ""
	}
	return c.Value
}
func (a *Auth) setCookie(w http.ResponseWriter, name, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode, MaxAge: seconds, Expires: time.Now().Add(time.Duration(seconds) * time.Second)})
}

func mutationAllowed(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("X-Requested-With") != "UptimeMonitor" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return false
		}
	}
	return true
}

func (a *Auth) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' https://cdn.tailwindcss.com; style-src 'self' 'unsafe-inline' https://cdnjs.cloudflare.com; font-src https://cdnjs.cloudflare.com; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		if !a.requests.allow("global", 3000) || !a.requests.allow(ip, 180) {
			w.Header().Set("Retry-After", "60")
			jsonError(w, 429, "Request rate exceeded")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !mutationAllowed(r) {
			jsonError(w, 403, "Request verification required")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		// The public HTML does not create an owner until the browser requests data.
		if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			http.NotFound(w, r)
			return
		}
		raw := cookieToken(r, sessionCookie)
		var identity *repository.Identity
		if raw != "" {
			identity, err = a.store.ResolveSession(r.Context(), tokenHash(raw))
			if err != nil {
				jsonError(w, 500, "Session lookup failed")
				return
			}
		}
		if identity == nil {
			if raw != "" {
				a.setCookie(w, sessionCookie, "", -1)
				jsonError(w, 401, "Session expired; reload the page")
				return
			}
			if r.Method != http.MethodGet || (r.URL.Path != "/api/v1/auth/me" && r.URL.Path != "/api/v1/websites") {
				jsonError(w, 401, "Initialize a session first")
				return
			}
			if !a.guests.allow(ip, 5) || !a.guests.allow("global", 100) {
				jsonError(w, 429, "Guest creation rate exceeded")
				return
			}
			raw, err = token()
			if err == nil {
				identity, err = a.store.CreateGuest(r.Context(), tokenHash(raw))
			}
			if err != nil {
				jsonError(w, 500, "Could not create guest session")
				return
			}
			a.setCookie(w, sessionCookie, raw, 7*86400)
		}
		r = r.WithContext(context.WithValue(repository.WithOwner(r.Context(), identity.ID), identityKey{}, identity))
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check") && !a.requests.allow("check:"+strconv.FormatInt(identity.ID, 10), 10) {
			jsonError(w, 429, "Manual check rate exceeded")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/auth/") {
			a.handle(w, r, identity, raw, ip)
			return
		}
		identityJSON, _ := json.Marshal(map[string]any{"user": identity, "import_available": !identity.Guest && cookieToken(r, importCookie) != ""})
		w.Header().Set("X-Uptime-Identity", string(identityJSON))
		next.ServeHTTP(w, r)
	})
}

func (a *Auth) handle(w http.ResponseWriter, r *http.Request, i *repository.Identity, raw, ip string) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/auth/")
	if path == "me" && r.Method == http.MethodGet {
		jsonResponse(w, 200, map[string]any{"user": i, "import_available": !i.Guest && cookieToken(r, importCookie) != ""})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		jsonError(w, 405, "Method not allowed")
		return
	}
	if path == "logout" {
		if err := a.store.Logout(r.Context(), tokenHash(raw)); err != nil {
			jsonError(w, 500, "Logout failed")
			return
		}
		a.setCookie(w, sessionCookie, "", -1)
		a.setCookie(w, importCookie, "", -1)
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	if path == "import" {
		guest := cookieToken(r, importCookie)
		if i.Guest || guest == "" {
			jsonError(w, 400, "No guest sites to import")
			return
		}
		if err := a.store.ImportGuest(r.Context(), i.ID, tokenHash(guest)); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				a.setCookie(w, importCookie, "", -1)
			}
			jsonError(w, 409, "Import unavailable or monitor limit reached")
			return
		}
		a.setCookie(w, importCookie, "", -1)
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	if path != "login" && path != "register" {
		http.NotFound(w, r)
		return
	}
	if !i.Guest {
		jsonError(w, 409, "Already signed in")
		return
	}
	if !a.attempts.allow(ip, 10) || !a.attempts.allow("global", 100) {
		jsonError(w, 429, "Too many authentication attempts")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		jsonError(w, 415, "Content-Type must be application/json")
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&req); err != nil {
		jsonError(w, 400, "Invalid JSON body")
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		jsonError(w, 400, "Expected one JSON object")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	address, err := mail.ParseAddress(req.Email)
	if err != nil || address.Address != req.Email || !strings.Contains(req.Email, "@") || len(req.Email) > 254 || len(req.Password) < 12 || len(req.Password) > 72 {
		jsonError(w, 400, "Use a valid email and a password of 12–72 bytes")
		return
	}
	select {
	case a.passwordSlots <- struct{}{}:
		defer func() { <-a.passwordSlots }()
	default:
		jsonError(w, 429, "Authentication busy; try again")
		return
	}
	newRaw, err := token()
	if err != nil {
		jsonError(w, 500, "Could not create session")
		return
	}
	if path == "register" {
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			jsonError(w, 500, "Password processing failed")
			return
		}
		if err = a.store.Register(r.Context(), i.ID, req.Email, string(hash), tokenHash(newRaw)); err != nil {
			if errors.Is(err, repository.ErrEmailExists) {
				jsonResponse(w, http.StatusConflict, map[string]string{"error": "An account with this email already exists. Please sign in.", "code": "email_exists"})
			} else if errors.Is(err, sql.ErrNoRows) {
				jsonError(w, http.StatusConflict, "Session changed or expired; reload the page")
			} else {
				jsonResponse(w, http.StatusInternalServerError, map[string]string{"error": "Could not create account. Please try again later."})
			}
			return
		}
		a.setCookie(w, importCookie, "", -1)
	} else {
		id, hash, lookupErr := a.store.Credentials(r.Context(), req.Email)
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			jsonError(w, 500, "Login unavailable")
			return
		}
		check := []byte(hash)
		if lookupErr != nil {
			check = a.dummy
		}
		passwordErr := bcrypt.CompareHashAndPassword(check, []byte(req.Password))
		if lookupErr != nil || passwordErr != nil {
			jsonError(w, 401, "Invalid email or password")
			return
		}
		// Preserve a guest capability briefly, only for an explicit import after login.
		transferRaw, tokenErr := token()
		if tokenErr != nil {
			jsonError(w, 500, "Could not create session")
			return
		}
		if err = a.store.LoginSession(r.Context(), id, tokenHash(raw), tokenHash(newRaw), tokenHash(transferRaw)); err != nil {
			jsonError(w, 500, "Login unavailable")
			return
		}
		a.setCookie(w, importCookie, transferRaw, 3600)
	}
	a.setCookie(w, sessionCookie, newRaw, 30*86400)
	jsonResponse(w, 200, map[string]bool{"ok": true})
}
