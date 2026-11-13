package pinger

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/notifier"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

func TestCheckDue(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	for _, interval := range []int{15, 60, 300} {
		for _, offset := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
			last := now.Add(-time.Duration(interval) * time.Second).Add(-offset)
			site := repository.Website{IsActive: true, IntervalSeconds: interval, LastCheckedAt: &last}
			if got := checkDue(site, now); got != (offset >= 0) {
				t.Errorf("interval=%d offset=%v due=%v", interval, offset, got)
			}
		}
	}
	if !checkDue(repository.Website{IsActive: true}, now) {
		t.Fatal("never checked site must be due")
	}
	if checkDue(repository.Website{}, now) {
		t.Fatal("inactive site must not be due")
	}
	future := now.Add(time.Hour)
	if checkDue(repository.Website{IsActive: true, LastCheckedAt: &future}, now) {
		t.Fatal("future check must not be due")
	}
}

type schedulerRepo struct {
	site    repository.Website
	entered chan struct{}
	release chan struct{}
}

func (r *schedulerRepo) GetActiveWebsites(context.Context) ([]repository.Website, error) {
	return []repository.Website{r.site}, nil
}
func (r *schedulerRepo) GetWebsiteByID(ctx context.Context, _ int) (*repository.Website, error) {
	select {
	case r.entered <- struct{}{}:
	default:
	}
	select {
	case <-r.release:
		return &r.site, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (*schedulerRepo) SaveCheckLogs(context.Context, *repository.CheckLog) error        { return nil }
func (*schedulerRepo) UpdateWebsiteStatus(context.Context, int, *int, *time.Time) error { return nil }

func TestSchedulerClaimsSiteAndCancelsWorkers(t *testing.T) {
	r := &schedulerRepo{site: repository.Website{ID: 1, IsActive: true}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	e := NewEngine(r, notifier.New("", ""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var workers sync.WaitGroup
	e.runCheckCycle(ctx, &workers)
	select {
	case <-r.entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	result := e.CheckAndSave(ctx, &r.site)
	if result.ErrorMessage == nil || *result.ErrorMessage != "A check is already running for this website" {
		t.Fatal("manual check must not overlap scheduler")
	}
	e.runCheckCycle(ctx, &workers)
	if len(e.checkSlots) != 1 {
		t.Fatal("duplicate scheduled check")
	}
	cancel()
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
	if len(e.checkSlots) != 0 {
		t.Fatal("capacity leaked")
	}
	if _, ok := e.inFlight.Load(1); ok {
		t.Fatal("site claim leaked")
	}
	e.Stop()
	e.Stop()
}
