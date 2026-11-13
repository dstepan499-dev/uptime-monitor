package repository

import (
	"context"
	"errors"
	"testing"
	"time"
)

type retentionFake struct {
	calls  int
	cutoff time.Time
	fail   bool
}

func (s *retentionFake) DeleteOldCheckLogs(_ context.Context, cutoff time.Time, size int) (int64, error) {
	s.calls++
	if size != 1000 {
		panic("unexpected batch size")
	}
	if !s.cutoff.IsZero() && !s.cutoff.Equal(cutoff) {
		panic("cutoff changed")
	}
	s.cutoff = cutoff
	if s.fail {
		return 0, errors.New("database unavailable")
	}
	if s.calls == 1 {
		return 1000, nil
	}
	return 3, nil
}
func TestCleanupHistory(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	s := &retentionFake{}
	count, err := CleanupHistory(context.Background(), s, 90, now)
	if err != nil || count != 1003 || s.calls != 2 || !s.cutoff.Equal(now.AddDate(0, 0, -90)) {
		t.Fatalf("count=%d calls=%d error=%v", count, s.calls, err)
	}
}
func TestCleanupHistoryDisabledInvalidAndCancelled(t *testing.T) {
	s := &retentionFake{}
	if _, err := CleanupHistory(context.Background(), s, 0, time.Now()); err != nil || s.calls != 0 {
		t.Fatal("disabled cleanup accessed storage")
	}
	for _, days := range []int{-1, 36501} {
		if _, err := CleanupHistory(context.Background(), s, days, time.Now()); err == nil {
			t.Fatal("invalid retention accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CleanupHistory(ctx, s, 90, time.Now()); !errors.Is(err, context.Canceled) || s.calls != 0 {
		t.Fatal("cancelled cleanup accessed storage")
	}
	s.fail = true
	if _, err := CleanupHistory(context.Background(), s, 90, time.Now()); err == nil {
		t.Fatal("database error lost")
	}
}
