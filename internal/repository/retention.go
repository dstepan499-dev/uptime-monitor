package repository

import (
	"context"
	"fmt"
	"log"
	"time"
)

// DeleteOldCheckLogs deletes a bounded batch; cutoff is fixed for the entire run.
func (r *Repository) DeleteOldCheckLogs(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize < 1 || batchSize > 10000 {
		return 0, fmt.Errorf("batch size must be 1–10000")
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM check_logs WHERE id IN
  (SELECT id FROM check_logs WHERE checked_at < $1 ORDER BY checked_at, id LIMIT $2)`, cutoff, batchSize)
	if err != nil {
		return 0, fmt.Errorf("delete expired check logs: %w", err)
	}
	return result.RowsAffected()
}

type HistoryStore interface {
	DeleteOldCheckLogs(context.Context, time.Time, int) (int64, error)
}

func CleanupHistory(ctx context.Context, store HistoryStore, days int, now time.Time) (int64, error) {
	if days < 0 || days > 36500 {
		return 0, fmt.Errorf("retention days must be 0–36500")
	}
	if days == 0 {
		return 0, nil
	}
	cutoff := now.UTC().AddDate(0, 0, -days)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		count, err := store.DeleteOldCheckLogs(ctx, cutoff, 1000)
		total += count
		if err != nil {
			return total, err
		}
		if count < 1000 {
			return total, nil
		}
	}
}

func RunRetention(ctx context.Context, store HistoryStore, days int) {
	if days == 0 {
		log.Print("[Retention] Disabled")
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		count, err := CleanupHistory(runCtx, store, days, time.Now())
		cancel()
		if err != nil {
			log.Printf("[Retention] Deleted %d records; cleanup error: %v", count, err)
		} else {
			log.Printf("[Retention] Deleted %d expired records", count)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
