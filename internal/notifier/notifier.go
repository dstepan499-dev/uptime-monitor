package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"time"
)

type Notifier struct {
	botToken string
	chatID   string
	client   *http.Client
}

func New(botToken, chatID string) *Notifier {
	return &Notifier{
		botToken: botToken,
		chatID:   chatID,
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (n *Notifier) IsEnabled() bool {
	return n.botToken != "" && n.chatID != ""
}

func (n *Notifier) SendMessage(message string) error {
	if !n.IsEnabled() {
		return nil
	}

	apiURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", n.botToken)
	payload := map[string]string{
		"chat_id":    n.chatID,
		"text":       message,
		"parse_mode": "HTML",
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal telegram payload: %w", err)
	}

	resp, err := n.client.Post(apiURL, "application/json", bytes.NewBuffer(body))
	if err != nil {
		log.Print("[Notifier] Telegram request failed (details omitted to protect token)")
		return fmt.Errorf("telegram request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("[Notifier] Telegram API returned status code %d", resp.StatusCode)
		return fmt.Errorf("telegram returned HTTP %d", resp.StatusCode)
	}

	return nil
}

func (n *Notifier) NotifySiteDown(name, siteURL string, statusCode int, errMsg string) {
	msg := fmt.Sprintf("🔴 <b>ALERT: Website DOWN!</b>\n\n<b>Name:</b> %s\n<b>URL:</b> %s\n<b>Status Code:</b> %d\n<b>Error:</b> %s\n<b>Time:</b> %s",
		html.EscapeString(name), html.EscapeString(siteURL), statusCode, html.EscapeString(errMsg), time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	_ = n.SendMessage(msg)
}

func (n *Notifier) NotifySiteRecovered(name, siteURL string, responseTime int) {
	msg := fmt.Sprintf("🟢 <b>RECOVERED: Website UP!</b>\n\n<b>Name:</b> %s\n<b>URL:</b> %s\n<b>Response Time:</b> %d ms\n<b>Time:</b> %s",
		html.EscapeString(name), html.EscapeString(siteURL), responseTime, time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	_ = n.SendMessage(msg)
}

func (n *Notifier) NotifySSLExpiryWarning(name, siteURL string, expiresAt time.Time, daysLeft int) {
	msg := fmt.Sprintf("⚠️ <b>WARNING: SSL Certificate Expiring Soon!</b>\n\n<b>Name:</b> %s\n<b>URL:</b> %s\n<b>Expires At:</b> %s (%d days left)\n<b>Time:</b> %s",
		html.EscapeString(name), html.EscapeString(siteURL), expiresAt.Format("2006-01-02"), daysLeft, time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	_ = n.SendMessage(msg)
}
