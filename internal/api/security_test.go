package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

func TestSecureHandler(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, origin, marker, password string
		want                                         int
	}{
		{"anonymous", "GET", "/", "", "", "", 401},
		{"wrong password", "GET", "/", "", "", "wrong", 401},
		{"authenticated", "GET", "/", "", "", "long-test-password", 204},
		{"health", "GET", "/healthz", "", "", "", 204},
		{"missing marker", "POST", "/api/v1/websites", "", "", "long-test-password", 403},
		{"cross origin", "POST", "/api/v1/websites", "https://other.example", "UptimeMonitor", "long-test-password", 403},
		{"valid mutation", "POST", "/api/v1/websites", "http://example.com", "UptimeMonitor", "long-test-password", 204},
		{"TLS proxy", "POST", "/api/v1/websites", "https://example.com", "UptimeMonitor", "long-test-password", 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := SecureHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), "admin", "long-test-password")
			r := httptest.NewRequest(tc.method, "http://example.com"+tc.path, nil)
			if tc.password != "" {
				r.SetBasicAuth("admin", tc.password)
			}
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("X-Requested-With", tc.marker)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d", w.Code, tc.want)
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing security header")
			}
		})
	}
}

func TestRateLimit(t *testing.T) {
	h := SecureHandler(http.NotFoundHandler(), "admin", "long-test-password")
	for i := 0; i <= 120; i++ {
		r := httptest.NewRequest("GET", "/", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if i == 120 && w.Code != http.StatusTooManyRequests {
			t.Fatalf("got %d", w.Code)
		}
	}
}

func TestDecodeWebsite(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"valid", `{"name":"Example","url":"https://example.com"}`, true},
		{"content", `{"name":"Example","url":"https://example.com","required_keyword":"Каталог","forbidden_keyword":"Database error"}`, true},
		{"conflicting content", `{"name":"Example","url":"https://example.com","required_keyword":"OK","forbidden_keyword":"ok"}`, false},
		{"long content", `{"name":"Example","url":"https://example.com","required_keyword":"` + strings.Repeat("x", 513) + `"}`, false},
		{"local", `{"name":"Example","url":"http://127.0.0.1"}`, false},
		{"scheme", `{"name":"Example","url":"file:///tmp/test"}`, false},
		{"timeout", `{"name":"Example","url":"https://example.com","timeout_seconds":11}`, false},
		{"multiple", `{"name":"Example","url":"https://example.com"} {}`, false},
		{"unknown", `{"name":"Example","url":"https://example.com","unknown":1}`, false},
		{"oversized", `{"name":"` + strings.Repeat("x", 17000) + `","url":"https://example.com"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			var site repository.Website
			err := decodeWebsite(httptest.NewRecorder(), r, &site)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, err=%v", tc.valid, err)
			}
		})
	}
}

func TestInternalErrorRedacted(t *testing.T) {
	w := httptest.NewRecorder()
	jsonError(w, 500, "sensitive database detail")
	if strings.Contains(w.Body.String(), "sensitive") {
		t.Fatal("internal details disclosed")
	}
}
