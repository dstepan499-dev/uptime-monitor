package pinger

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/notifier"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

type CheckResult struct {
	WebsiteID      int
	StatusCode     *int
	ResponseTimeMS int
	IsSuccessful   bool
	ErrorMessage   *string
	SSLExpiresAt   *time.Time
}

type Engine struct {
	repo         *repository.Repository
	notifier     *notifier.Notifier
	statusMap    sync.Map // map[int]bool (last status: true for UP, false for DOWN)
	sslNotifyMap sync.Map // map[int]time.Time (last ssl alert sent time)
	stopChan     chan struct{}
	checkSlots   chan struct{}
}

func NewEngine(repo *repository.Repository, notif *notifier.Notifier) *Engine {
	return &Engine{
		repo:       repo,
		notifier:   notif,
		stopChan:   make(chan struct{}),
		checkSlots: make(chan struct{}, 10),
	}
}

func (e *Engine) Start(ctx context.Context, checkInterval time.Duration) {
	log.Printf("[Pinger] Engine started with check interval %v", checkInterval)
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()

	e.runCheckCycle(ctx)

	for {
		select {
		case <-ticker.C:
			e.runCheckCycle(ctx)
		case <-e.stopChan:
			log.Println("[Pinger] Engine stopping...")
			return
		case <-ctx.Done():
			log.Println("[Pinger] Context cancelled, engine stopping...")
			return
		}
	}
}

func (e *Engine) Stop() {
	close(e.stopChan)
}

func (e *Engine) runCheckCycle(ctx context.Context) {
	websites, err := e.repo.GetActiveWebsites(ctx)
	if err != nil {
		log.Printf("[Pinger] Error fetching active websites: %v", err)
		return
	}

	if len(websites) == 0 {
		return
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 10)

	for i := range websites {
		w := websites[i]
		wg.Add(1)
		sem <- struct{}{}

		go func(site repository.Website) {
			defer wg.Done()
			defer func() { <-sem }()

			e.CheckAndSave(ctx, &site)
		}(w)
	}

	wg.Wait()
}

func (e *Engine) CheckAndSave(ctx context.Context, w *repository.Website) *CheckResult {
	select {
	case e.checkSlots <- struct{}{}:
		defer func() { <-e.checkSlots }()
	case <-ctx.Done():
		message := "Check cancelled while waiting for capacity"
		return &CheckResult{WebsiteID: w.ID, ErrorMessage: &message}
	}
	statusCode, responseMS, sslExpiry, pingErr := PingWebsite(ctx, w)

	isSuccessful := pingErr == nil && statusCode >= 200 && statusCode < 400
	var sc *int
	if statusCode > 0 {
		sc = &statusCode
	}

	var errMsg *string
	if pingErr != nil {
		errStr := pingErr.Error()
		errMsg = &errStr
	}

	logEntry := repository.CheckLog{
		WebsiteID:      w.ID,
		StatusCode:     sc,
		ResponseTimeMS: responseMS,
		IsSuccessful:   isSuccessful,
		ErrorMessage:   errMsg,
		CheckedAt:      time.Now(),
	}

	if err := e.repo.SaveCheckLogs(ctx, &logEntry); err != nil {
		log.Printf("[Pinger] Failed to save check log for website %d (%s): %v", w.ID, w.Name, err)
	}

	if err := e.repo.UpdateWebsiteStatus(ctx, w.ID, sc, sslExpiry); err != nil {
		log.Printf("[Pinger] Failed to update website status for %d (%s): %v", w.ID, w.Name, err)
	}

	lastStatus, existed := e.statusMap.Load(w.ID)
	if !existed {
		if w.LastStatusCode != nil {
			e.statusMap.Store(w.ID, *w.LastStatusCode >= 200 && *w.LastStatusCode < 400)
		} else {
			e.statusMap.Store(w.ID, isSuccessful)
		}
	} else {
		wasUp := lastStatus.(bool)
		if wasUp && !isSuccessful {
			e.statusMap.Store(w.ID, false)
			e.notifier.NotifySiteDown(w.Name, w.URL, statusCode, func() string {
				if errMsg != nil {
					return *errMsg
				}
				return fmt.Sprintf("HTTP Status Code %d", statusCode)
			}())
		} else if !wasUp && isSuccessful {
			e.statusMap.Store(w.ID, true)
			e.notifier.NotifySiteRecovered(w.Name, w.URL, responseMS)
		}
	}

	if sslExpiry != nil {
		daysLeft := int(time.Until(*sslExpiry).Hours() / 24)
		if daysLeft <= 14 {
			lastAlert, alerted := e.sslNotifyMap.Load(w.ID)
			if !alerted || time.Since(lastAlert.(time.Time)) > 24*time.Hour {
				e.sslNotifyMap.Store(w.ID, time.Now())
				e.notifier.NotifySSLExpiryWarning(w.Name, w.URL, *sslExpiry, daysLeft)
			}
		}
	}

	return &CheckResult{
		WebsiteID:      w.ID,
		StatusCode:     sc,
		ResponseTimeMS: responseMS,
		IsSuccessful:   isSuccessful,
		ErrorMessage:   errMsg,
		SSLExpiresAt:   sslExpiry,
	}
}

func PingWebsite(ctx context.Context, w *repository.Website) (int, int, *time.Time, error) {
	if err := ValidateURL(w.URL); err != nil {
		return 0, 0, nil, err
	}
	return pingWebsite(ctx, w, monitoringTransport)
}

// pingWebsite accepts a transport so unit tests can use an isolated local server.
func pingWebsite(ctx context.Context, w *repository.Website, transport http.RoundTripper) (int, int, *time.Time, error) {
	start := time.Now()

	timeout := time.Duration(w.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if timeout > 10*time.Second {
		timeout = 10 * time.Second
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("stopped after 5 redirects")
			}
			return ValidateURL(req.URL.String())
		},
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, w.URL, nil)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "UptimeMonitor/1.0 (+https://github.com/dstepan499-dev/uptime-monitor)")

	resp, err := client.Do(req)
	elapsed := time.Since(start)
	responseTimeMS := int(elapsed.Milliseconds())

	var sslExpiry *time.Time

	if err != nil {
		return 0, responseTimeMS, sslExpiry, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		expiry := resp.TLS.PeerCertificates[0].NotAfter
		sslExpiry = &expiry
	}

	return resp.StatusCode, responseTimeMS, sslExpiry, nil
}
