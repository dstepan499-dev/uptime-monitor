package pinger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

func TestPingWebsite_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}))
	defer ts.Close()

	w := &repository.Website{
		ID:             1,
		Name:           "Test Server",
		URL:            ts.URL,
		TimeoutSeconds: 2,
	}

	statusCode, responseTimeMS, _, err := pingWebsite(context.Background(), w, ts.Client().Transport)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if statusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", statusCode)
	}

	if responseTimeMS < 0 {
		t.Errorf("expected non-negative response time, got %d", responseTimeMS)
	}
}

func TestPingWebsite_ServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	w := &repository.Website{
		ID:             2,
		Name:           "Error Server",
		URL:            ts.URL,
		TimeoutSeconds: 2,
	}

	statusCode, _, _, err := pingWebsite(context.Background(), w, ts.Client().Transport)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if statusCode != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", statusCode)
	}
}

func TestPingWebsite_TLSExpiry(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer ts.Close()
	w := &repository.Website{URL: ts.URL, TimeoutSeconds: 2}
	_, _, expiry, err := pingWebsite(context.Background(), w, ts.Client().Transport)
	if err != nil || expiry == nil || !expiry.Equal(ts.Certificate().NotAfter) {
		t.Fatalf("expiry=%v, error=%v", expiry, err)
	}
}

func TestPingWebsite_RejectsLocalTarget(t *testing.T) {
	w := &repository.Website{URL: "http://127.0.0.1", TimeoutSeconds: 1}
	if _, _, _, err := PingWebsite(context.Background(), w); err == nil {
		t.Fatal("production entry point must reject local targets")
	}
}

func TestPingWebsite_RejectsLocalRedirect(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/", http.StatusFound)
	}))
	defer ts.Close()
	w := &repository.Website{URL: ts.URL, TimeoutSeconds: 1}
	if _, _, _, err := pingWebsite(context.Background(), w, ts.Client().Transport); err == nil {
		t.Fatal("redirect to a local target must be rejected")
	}
}
