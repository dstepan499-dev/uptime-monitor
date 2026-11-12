package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// SecureHandler protects both the dashboard and API. Deploy behind HTTPS.
// The shared budget is deliberately bounded and does not trust proxy headers.
func SecureHandler(next http.Handler, username, password string) http.Handler {
	userHash, passwordHash := sha256.Sum256([]byte(username)), sha256.Sum256([]byte(password))
	var mu sync.Mutex
	window, requests := time.Now(), 0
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
		mu.Lock()
		if time.Since(window) >= time.Minute {
			window, requests = time.Now(), 0
		}
		requests++
		allowed := requests <= 120
		mu.Unlock()
		if !allowed {
			w.Header().Set("Retry-After", "60")
			jsonError(w, http.StatusTooManyRequests, "Request rate exceeded")
			return
		}
		u, p, ok := r.BasicAuth()
		uh, ph := sha256.Sum256([]byte(u)), sha256.Sum256([]byte(p))
		valid := subtle.ConstantTimeCompare(uh[:], userHash[:]) & subtle.ConstantTimeCompare(ph[:], passwordHash[:])
		if username == "" || len(password) < 16 || !ok || valid != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Uptime Monitor", charset="UTF-8"`)
			jsonError(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			origin := r.Header.Get("Origin")
			if origin != "" {
				o, err := url.Parse(origin)
				// TLS may terminate at a reverse proxy. Never trust forwarded headers;
				// require the original Host and the custom mutation header instead.
				if err != nil || o.Host != r.Host || (o.Scheme != "http" && o.Scheme != "https") || o.User != nil {
					jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("X-Requested-With") != "UptimeMonitor" {
				jsonError(w, http.StatusForbidden, "Request verification required")
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		next.ServeHTTP(w, r)
	})
}
