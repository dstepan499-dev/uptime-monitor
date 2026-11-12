package notifier

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNotificationEscapesHTML(t *testing.T) {
	n := New("test-token", "test-chat")
	n.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		text := payload["text"]
		if strings.Contains(text, "<unsafe>") || !strings.Contains(text, "&lt;unsafe&gt;") {
			t.Fatalf("unescaped message: %s", text)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})
	n.NotifySiteDown("<unsafe>", "https://example.com/?a=1&b=2", 500, "<unsafe>")
}

func TestSendMessageReturnsAPIError(t *testing.T) {
	n := New("test-token", "test-chat")
	n.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})
	if err := n.SendMessage("test"); err == nil {
		t.Fatal("expected API error")
	}
}

func TestNotifier_IsEnabled(t *testing.T) {
	nEmpty := New("", "")
	if nEmpty.IsEnabled() {
		t.Errorf("expected disabled when tokens are empty")
	}

	nTokenOnly := New("token123", "")
	if nTokenOnly.IsEnabled() {
		t.Errorf("expected disabled when chatID is empty")
	}

	nValid := New("token123", "chat123")
	if !nValid.IsEnabled() {
		t.Errorf("expected enabled when botToken and chatID are provided")
	}
}
