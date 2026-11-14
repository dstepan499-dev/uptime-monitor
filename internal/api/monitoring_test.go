package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dstepan499-dev/uptime-monitor/internal/notifier"
	"github.com/dstepan499-dev/uptime-monitor/internal/pinger"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

type monitoringRepo struct {
	websiteRepository
	id     int
	active bool
	calls  int
	err    error
}

func (r *monitoringRepo) GetWebsiteByID(_ context.Context, id int) (*repository.Website, error) {
	return &repository.Website{ID: id}, nil
}

func (r *monitoringRepo) SetWebsiteActive(_ context.Context, id int, active bool) error {
	r.id, r.active = id, active
	r.calls++
	return r.err
}

func TestMonitoringEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name, method, body, contentType string
		err                             error
		want, calls                     int
		active                          bool
	}{
		{"pause", "PATCH", `{"is_active":false}`, "application/json", nil, 200, 1, false},
		{"resume", "PATCH", `{"is_active":true}`, "application/json", nil, 200, 1, true},
		{"missing", "PATCH", `{}`, "application/json", nil, 400, 0, false},
		{"null", "PATCH", `{"is_active":null}`, "application/json", nil, 400, 0, false},
		{"wrong type", "PATCH", `{"is_active":"false"}`, "application/json", nil, 400, 0, false},
		{"unknown field", "PATCH", `{"is_active":false,"name":"changed"}`, "application/json", nil, 400, 0, false},
		{"trailing object", "PATCH", `{"is_active":false}{}`, "application/json", nil, 400, 0, false},
		{"oversized", "PATCH", `{"is_active":false}` + strings.Repeat(" ", 17000), "application/json", nil, 400, 0, false},
		{"content type", "PATCH", `{"is_active":false}`, "text/plain", nil, 415, 0, false},
		{"method", "GET", ``, "", nil, 405, 0, false},
		{"not found", "PATCH", `{"is_active":false}`, "application/json", sql.ErrNoRows, 404, 1, false},
		{"database error", "PATCH", `{"is_active":false}`, "application/json", errors.New("private detail"), 500, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &monitoringRepo{err: tc.err}
			s := &Server{repo: repo, engine: pinger.NewEngine(nil, notifier.New("", ""))}
			mux := http.NewServeMux()
			s.RegisterRoutes(mux)
			r := httptest.NewRequest(tc.method, "/api/v1/websites/7/monitoring", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.want || repo.calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, repo.calls, w.Body.String())
			}
			if repo.calls > 0 && (repo.id != 7 || repo.active != tc.active) {
				t.Fatal("incorrect state update")
			}
			if strings.Contains(w.Body.String(), "private detail") {
				t.Fatal("database details leaked")
			}
		})
	}
}
