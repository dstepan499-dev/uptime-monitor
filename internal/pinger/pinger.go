package pinger

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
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

type Repository interface {
	GetActiveWebsites(context.Context) ([]repository.Website, error)
	GetWebsiteByID(context.Context, int) (*repository.Website, error)
	SaveCheckLogs(context.Context, *repository.CheckLog) error
	UpdateWebsiteStatus(context.Context, int, *int, *time.Time) error
}

type Engine struct {
	repo         Repository
	notifier     *notifier.Notifier
	statusMap    sync.Map // map[int]bool (last status: true for UP, false for DOWN)
	sslNotifyMap sync.Map // map[int]time.Time (last ssl alert sent time)
	stopChan     chan struct{}
	checkSlots   chan struct{}
	inFlight     sync.Map
	stopOnce     sync.Once
	notifyMu     sync.Mutex
	notifyEpoch  map[int]uint64
	confirming   sync.Map
	probe        func(context.Context, *repository.Website) (int, int, *time.Time, error)
	retryDelay   time.Duration
}

func NewEngine(repo Repository, notif *notifier.Notifier) *Engine {
	return &Engine{
		repo:        repo,
		notifier:    notif,
		stopChan:    make(chan struct{}),
		checkSlots:  make(chan struct{}, 10),
		notifyEpoch: make(map[int]uint64),
		probe:       PingWebsite,
		retryDelay:  5 * time.Second,
	}
}

func (e *Engine) Start(ctx context.Context, checkInterval time.Duration) {
	ctx, cancel := context.WithCancel(ctx)
	if checkInterval <= 0 {
		checkInterval = time.Second
	}
	log.Printf("[Pinger] Scheduler started with polling interval %v", checkInterval)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()

	e.runCheckCycle(ctx, &workers)

	for {
		select {
		case <-ticker.C:
			e.runCheckCycle(ctx, &workers)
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
	e.stopOnce.Do(func() { close(e.stopChan) })
}

func (e *Engine) IsConfirming(id int) bool {
	_, ok := e.confirming.Load(id)
	return ok
}

// ResetNotificationState establishes a fresh baseline after a monitoring change.
// Epochs prevent an older in-flight check from restoring a stale baseline.
func (e *Engine) ResetNotificationState(id int) {
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.notifyEpoch[id]++
	e.statusMap.Delete(id)
	e.sslNotifyMap.Delete(id)
}

func (e *Engine) runCheckCycle(ctx context.Context, workers *sync.WaitGroup) {
	websites, err := e.repo.GetActiveWebsites(ctx)
	if err != nil {
		log.Printf("[Pinger] Error fetching active websites: %v", err)
		return
	}

	// Prefer the most overdue site when capacity is limited.
	sort.SliceStable(websites, func(i, j int) bool {
		return nextCheckAt(websites[i]).Before(nextCheckAt(websites[j]))
	})

	for _, site := range websites {
		if ctx.Err() != nil {
			return
		}
		if !checkDue(site, time.Now()) {
			continue
		}
		if _, loaded := e.inFlight.LoadOrStore(site.ID, struct{}{}); loaded {
			continue
		}
		select {
		case e.checkSlots <- struct{}{}:
		default:
			e.inFlight.Delete(site.ID)
			return
		}
		workers.Add(1)
		go func(id int) {
			defer workers.Done()
			defer e.inFlight.Delete(id)
			defer func() { <-e.checkSlots }()
			// Re-read after claiming the site: a manual check may have just finished.
			current, err := e.repo.GetWebsiteByID(ctx, id)
			if err != nil {
				log.Printf("[Pinger] Failed to reload website %d: %v", id, err)
				return
			}
			if current != nil && checkDue(*current, time.Now()) {
				e.checkAndSave(ctx, current)
			}
		}(site.ID)
	}
}

func checkDue(site repository.Website, now time.Time) bool {
	if !site.IsActive {
		return false
	}
	return !now.Before(nextCheckAt(site))
}

func nextCheckAt(site repository.Website) time.Time {
	if site.LastCheckedAt == nil {
		return time.Time{}
	}
	interval := site.IntervalSeconds
	if interval < 10 || interval > 86400 {
		interval = 60
	}
	return site.LastCheckedAt.Add(time.Duration(interval) * time.Second)
}

func (e *Engine) CheckAndSave(ctx context.Context, w *repository.Website) *CheckResult {
	if _, loaded := e.inFlight.LoadOrStore(w.ID, struct{}{}); loaded {
		message := "A check is already running for this website"
		return &CheckResult{WebsiteID: w.ID, ErrorMessage: &message}
	}
	defer e.inFlight.Delete(w.ID)
	select {
	case e.checkSlots <- struct{}{}:
		defer func() { <-e.checkSlots }()
	case <-ctx.Done():
		message := "Check cancelled while waiting for capacity"
		return &CheckResult{WebsiteID: w.ID, ErrorMessage: &message}
	}
	return e.checkAndSave(ctx, w)
}

func (e *Engine) checkAndSave(ctx context.Context, w *repository.Website) *CheckResult {
	e.notifyMu.Lock()
	epoch := e.notifyEpoch[w.ID]
	e.notifyMu.Unlock()
	statusCode, responseMS, sslExpiry, pingErr := e.probe(ctx, w)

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

	if !isSuccessful && w.IsActive && ctx.Err() == nil {
		e.confirming.Store(w.ID, struct{}{})
		defer e.confirming.Delete(w.ID)
		for attempt := 0; attempt < 2; attempt++ {
			timer := time.NewTimer(e.retryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return &CheckResult{WebsiteID: w.ID, ErrorMessage: errMsg}
			case <-e.stopChan:
				timer.Stop()
				return &CheckResult{WebsiteID: w.ID, ErrorMessage: errMsg}
			case <-timer.C:
			}
			e.notifyMu.Lock()
			changed := epoch != e.notifyEpoch[w.ID]
			e.notifyMu.Unlock()
			if changed {
				return &CheckResult{WebsiteID: w.ID, ErrorMessage: errMsg}
			}
			statusCode, responseMS, sslExpiry, pingErr = e.probe(ctx, w)
			if ctx.Err() != nil {
				return &CheckResult{WebsiteID: w.ID, ErrorMessage: errMsg}
			}
			isSuccessful = pingErr == nil && statusCode >= 200 && statusCode < 400
			sc, errMsg = nil, nil
			if statusCode > 0 {
				code := statusCode
				sc = &code
			}
			if pingErr != nil {
				message := pingErr.Error()
				errMsg = &message
			}
			confirmation := repository.CheckLog{WebsiteID: w.ID, StatusCode: sc, ResponseTimeMS: responseMS, IsSuccessful: isSuccessful, ErrorMessage: errMsg, CheckedAt: time.Now(), IsConfirmation: true}
			if err := e.repo.SaveCheckLogs(ctx, &confirmation); err != nil {
				log.Printf("[Pinger] Failed to save confirmation for %d: %v", w.ID, err)
			}
			if isSuccessful {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return &CheckResult{WebsiteID: w.ID, ErrorMessage: errMsg}
	}

	if err := e.repo.UpdateWebsiteStatus(ctx, w.ID, sc, sslExpiry); err != nil {
		log.Printf("[Pinger] Failed to update website status for %d (%s): %v", w.ID, w.Name, err)
	}

	e.notifyMu.Lock()
	if w.IsActive && epoch == e.notifyEpoch[w.ID] {
		e.sendCheckNotifications(w, isSuccessful, statusCode, responseMS, errMsg, sslExpiry)
	}
	e.notifyMu.Unlock()

	return &CheckResult{
		WebsiteID:      w.ID,
		StatusCode:     sc,
		ResponseTimeMS: responseMS,
		IsSuccessful:   isSuccessful,
		ErrorMessage:   errMsg,
		SSLExpiresAt:   sslExpiry,
	}
}

func (e *Engine) sendCheckNotifications(w *repository.Website, isSuccessful bool, statusCode, responseMS int, errMsg *string, sslExpiry *time.Time) {
	lastStatus, existed := e.statusMap.Load(w.ID)
	if !existed {
		e.statusMap.Store(w.ID, isSuccessful)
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

	if resp.StatusCode >= 200 && resp.StatusCode < 400 && (w.RequiredKeyword != "" || w.ForbiddenKeyword != "") {
		const maxBody = 2 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		responseTimeMS = int(time.Since(start).Milliseconds())
		if err != nil {
			return resp.StatusCode, responseTimeMS, sslExpiry, fmt.Errorf("failed to read content: %w", err)
		}
		if len(body) > maxBody {
			return resp.StatusCode, responseTimeMS, sslExpiry, fmt.Errorf("content exceeds 2 MiB limit")
		}
		content := strings.ToLower(string(body))
		if w.ForbiddenKeyword != "" && strings.Contains(content, strings.ToLower(w.ForbiddenKeyword)) {
			return resp.StatusCode, responseTimeMS, sslExpiry, fmt.Errorf("forbidden text found: %q", w.ForbiddenKeyword)
		}
		if w.RequiredKeyword != "" && !strings.Contains(content, strings.ToLower(w.RequiredKeyword)) {
			return resp.StatusCode, responseTimeMS, sslExpiry, fmt.Errorf("required text not found: %q", w.RequiredKeyword)
		}
	}
	return resp.StatusCode, responseTimeMS, sslExpiry, nil
}
