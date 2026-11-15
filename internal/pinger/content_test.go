package pinger

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/notifier"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

func TestContentMatching(t *testing.T) {
	for _, tc := range []struct{ name, body, required, forbidden, want string }{
		{"match", "<h1>КАТАЛОГ</h1>", "Каталог", "Database error", ""},
		{"missing", "<html></html>", "Каталог", "", "required text not found"},
		{"forbidden", "Error establishing DATABASE connection", "", "database connection", "forbidden text found"},
		{"both", "Catalog Database error", "catalog", "database error", "forbidden text found"},
		{"oversize", strings.Repeat("a", (2<<20)+1), "a", "", "content exceeds"},
		{"disabled", "Database error", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tc.body)) }))
			defer ts.Close()
			site := &repository.Website{URL: ts.URL, RequiredKeyword: tc.required, ForbiddenKeyword: tc.forbidden, TimeoutSeconds: 2}
			code, _, _, err := pingWebsite(context.Background(), site, ts.Client().Transport)
			if code != 200 || (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
				t.Fatalf("code=%d err=%v", code, err)
			}
		})
	}
}

type confirmationRepo struct {
	schedulerRepo
	logs    []repository.CheckLog
	updates int
}

func (r *confirmationRepo) SaveCheckLogs(_ context.Context, entry *repository.CheckLog) error {
	r.logs = append(r.logs, *entry)
	return nil
}
func (r *confirmationRepo) UpdateWebsiteStatus(context.Context, int, *int, *time.Time) error {
	r.updates++
	return nil
}

func TestFailureConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name            string
		codes           []int
		active, success bool
	}{
		{"healthy", []int{200}, true, true},
		{"transient", []int{500, 200}, true, true},
		{"late recovery", []int{500, 500, 200}, true, true},
		{"confirmed", []int{500, 500, 500}, true, false},
		{"paused manual", []int{500}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &confirmationRepo{}
			e := NewEngine(r, notifier.New("", ""))
			e.retryDelay = 0
			e.statusMap.Store(1, true)
			calls := 0
			e.probe = func(context.Context, *repository.Website) (int, int, *time.Time, error) {
				if calls > 0 && !e.IsConfirming(1) {
					t.Fatal("confirmation state missing")
				}
				code := tc.codes[calls]
				calls++
				return code, 1, nil, nil
			}
			result := e.CheckAndSave(context.Background(), &repository.Website{ID: 1, IsActive: tc.active})
			if result.IsSuccessful != tc.success || calls != len(tc.codes) || len(r.logs) != calls || r.updates != 1 || e.IsConfirming(1) {
				t.Fatalf("result=%+v calls=%d logs=%d updates=%d", result, calls, len(r.logs), r.updates)
			}
			for i, entry := range r.logs {
				if entry.IsConfirmation != (i > 0) {
					t.Fatal("incorrect confirmation flag")
				}
			}
			if tc.active {
				if status, _ := e.statusMap.Load(1); status != tc.success {
					t.Fatal("notification status not confirmed")
				}
			}
		})
	}
}

func TestConfirmationCancellation(t *testing.T) {
	r := &confirmationRepo{}
	e := NewEngine(r, notifier.New("", ""))
	ctx, cancel := context.WithCancel(context.Background())
	e.probe = func(context.Context, *repository.Website) (int, int, *time.Time, error) {
		cancel()
		return 0, 0, nil, fmt.Errorf("network failure")
	}
	e.CheckAndSave(ctx, &repository.Website{ID: 1, IsActive: true})
	if r.updates != 0 || e.IsConfirming(1) {
		t.Fatal("cancelled checks must not finalize status")
	}
}

func TestConfirmationSettingsChanged(t *testing.T) {
	r := &confirmationRepo{}
	e := NewEngine(r, notifier.New("", ""))
	e.retryDelay = 0
	calls := 0
	e.probe = func(context.Context, *repository.Website) (int, int, *time.Time, error) {
		calls++
		e.ResetNotificationState(1)
		return 500, 1, nil, nil
	}
	e.CheckAndSave(context.Background(), &repository.Website{ID: 1, IsActive: true})
	if calls != 1 || r.updates != 0 || e.IsConfirming(1) {
		t.Fatal("settings change must cancel confirmation")
	}
}
