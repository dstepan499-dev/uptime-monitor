package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type Repository struct {
	db *sql.DB
}

const websiteColumns = `id, name, url, interval_seconds, timeout_seconds, is_active, last_status_code, last_checked_at, created_at, ssl_expires_at, required_keyword, forbidden_keyword, last_successful`

func scanWebsite(row interface{ Scan(...any) error }, w *Website) error {
	return row.Scan(&w.ID, &w.Name, &w.URL, &w.IntervalSeconds, &w.TimeoutSeconds, &w.IsActive, &w.LastStatusCode, &w.LastCheckedAt, &w.CreatedAt, &w.SSLExpiresAt, &w.RequiredKeyword, &w.ForbiddenKeyword, &w.LastSuccessful)
}

func New(connString string) (*Repository, error) {
	db, err := sql.Open("pgx", connString)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	db.SetMaxOpenConns(25)                 //лимит на количество одновременно открытых соединений
	db.SetMaxIdleConns(5)                  //лимит на количество неактивных соединений
	db.SetConnMaxLifetime(5 * time.Minute) //время жизни соединения с бд

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &Repository{db: db}, nil
}

func (r *Repository) InitSchema(ctx context.Context) error {
	schema := `
	CREATE TABLE IF NOT EXISTS websites (
		id SERIAL PRIMARY KEY,
		name VARCHAR(255) NOT NULL,
		url VARCHAR(255) NOT NULL,
		interval_seconds INTEGER DEFAULT 60,
		timeout_seconds INTEGER DEFAULT 5,
		is_active BOOLEAN DEFAULT TRUE,
		last_status_code INTEGER,
		last_checked_at TIMESTAMPTZ,
		ssl_expires_at TIMESTAMPTZ,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS check_logs (
		id SERIAL PRIMARY KEY,
		website_id INTEGER NOT NULL REFERENCES websites(id) ON DELETE CASCADE,
		status_code INTEGER,
		response_time_ms INTEGER,
		is_successful BOOLEAN NOT NULL,
		error_message TEXT,
		checked_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE INDEX IF NOT EXISTS idx_check_logs_website_id_checked_at ON check_logs(website_id, checked_at DESC);
 ALTER TABLE websites ADD COLUMN IF NOT EXISTS required_keyword TEXT NOT NULL DEFAULT '';
 ALTER TABLE websites ADD COLUMN IF NOT EXISTS forbidden_keyword TEXT NOT NULL DEFAULT '';
 ALTER TABLE websites ADD COLUMN IF NOT EXISTS last_successful BOOLEAN;
 ALTER TABLE check_logs ADD COLUMN IF NOT EXISTS is_confirmation BOOLEAN NOT NULL DEFAULT FALSE;
 CREATE INDEX IF NOT EXISTS idx_check_logs_checked_at ON check_logs(checked_at);
	`
	_, err := r.db.ExecContext(ctx, schema)
	if err != nil {
		return fmt.Errorf("failed to initialize schema: %w", err)
	}
	return nil
}

func (r *Repository) Close() error {
	return r.db.Close()
}

func (r *Repository) CreateWebsite(ctx context.Context, website *Website) error {
	if website.IntervalSeconds <= 0 {
		website.IntervalSeconds = 60
	}
	if website.TimeoutSeconds <= 0 {
		website.TimeoutSeconds = 5
	}
	website.IsActive = true

	id := ownerID(ctx)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var guest bool
	if err = tx.QueryRowContext(ctx, `SELECT email IS NULL FROM owners WHERE id=$1 AND (expires_at IS NULL OR expires_at>now()) FOR UPDATE`, id).Scan(&guest); err != nil {
		return err
	}
	limit := 10
	if guest {
		limit = 3
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM websites WHERE owner_id=$1`, id).Scan(&count); err != nil {
		return err
	}
	if count >= limit {
		return ErrMonitorLimit
	}
	if website.IntervalSeconds < 60 {
		website.IntervalSeconds = 60
	}
	query := `INSERT INTO websites (name, url, interval_seconds, timeout_seconds, is_active, owner_id, required_keyword, forbidden_keyword) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, created_at;`
	err = tx.QueryRowContext(ctx, query, website.Name, website.URL, website.IntervalSeconds, website.TimeoutSeconds, website.IsActive, id, website.RequiredKeyword, website.ForbiddenKeyword).Scan(&website.ID, &website.CreatedAt)
	if err != nil {
		return fmt.Errorf("failed to create website: %w", err)
	}

	return tx.Commit()
}

func (r *Repository) GetAllWebsites(ctx context.Context) ([]Website, error) {
	query := `SELECT ` + websiteColumns + ` FROM websites WHERE owner_id=$1 ORDER BY id ASC;`
	rows, err := r.db.QueryContext(ctx, query, ownerID(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to query websites: %w", err)
	}
	defer rows.Close()

	var websites []Website
	for rows.Next() {
		var w Website
		if err := scanWebsite(rows, &w); err != nil {
			return nil, fmt.Errorf("failed to scan website: %w", err)
		}
		websites = append(websites, w)
	}
	return websites, nil
}

func (r *Repository) GetWebsiteByID(ctx context.Context, id int) (*Website, error) {
	query := `SELECT ` + websiteColumns + ` FROM websites WHERE id = $1 AND ($2 OR owner_id=$3) AND EXISTS(SELECT 1 FROM owners o WHERE o.id=websites.owner_id AND (o.expires_at IS NULL OR o.expires_at>now()));`
	var w Website
	internal, owner := scope(ctx)
	err := scanWebsite(r.db.QueryRowContext(ctx, query, id, internal, owner), &w)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get website: %w", err)
	}

	return &w, nil
}

func (r *Repository) GetActiveWebsites(ctx context.Context) ([]Website, error) {
	query := `SELECT ` + websiteColumns + ` FROM websites WHERE is_active AND EXISTS(SELECT 1 FROM owners o WHERE o.id=websites.owner_id AND (o.expires_at IS NULL OR o.expires_at>now()));`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to query active websittes: %w", err)
	}
	defer rows.Close()

	var websites []Website
	for rows.Next() {
		var w Website
		if err := scanWebsite(rows, &w); err != nil {
			return nil, fmt.Errorf("failed to scan: %w", err)
		}

		websites = append(websites, w)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error: %w", err)
	}
	return websites, nil
}

func (r *Repository) SaveCheckLogs(ctx context.Context, log *CheckLog) error {
	query := `INSERT INTO check_logs (website_id, status_code, response_time_ms, is_successful, error_message, is_confirmation) VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := r.db.ExecContext(ctx, query, log.WebsiteID, log.StatusCode, log.ResponseTimeMS, log.IsSuccessful, log.ErrorMessage, log.IsConfirmation)
	if err != nil {
		return fmt.Errorf("failed to save logs: %w", err)
	}

	return nil
}

func (r *Repository) UpdateWebsiteStatus(ctx context.Context, websiteID int, statusCode *int, sslExpiresAt *time.Time) error {
	query := `UPDATE websites 
	SET last_status_code = $1, ssl_expires_at = $2, last_checked_at = CURRENT_TIMESTAMP,
	last_successful = (SELECT is_successful FROM check_logs WHERE website_id=$3 ORDER BY checked_at DESC, id DESC LIMIT 1)
	WHERE id = $3`
	_, err := r.db.ExecContext(ctx, query, statusCode, sslExpiresAt, websiteID)
	if err != nil {
		return fmt.Errorf("failed to update website status: %w", err)
	}

	return nil
}

func (r *Repository) UpdateWebsite(ctx context.Context, w *Website) error {
	query := `UPDATE websites SET name = $1, url = $2, interval_seconds = $3, timeout_seconds = $4, is_active = $5, required_keyword=$8, forbidden_keyword=$9 WHERE id = $6 AND owner_id=$7;`
	res, err := r.db.ExecContext(ctx, query, w.Name, w.URL, w.IntervalSeconds, w.TimeoutSeconds, w.IsActive, w.ID, ownerID(ctx), w.RequiredKeyword, w.ForbiddenKeyword)
	if err != nil {
		return fmt.Errorf("failed to update website: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return fmt.Errorf("website not found or no changes made")
	}
	return nil
}

// SetWebsiteActive changes only scheduling state, preserving settings and history.
func (r *Repository) SetWebsiteActive(ctx context.Context, id int, active bool) error {
	res, err := r.db.ExecContext(ctx, `UPDATE websites SET is_active = $1 WHERE id = $2 AND owner_id=$3`, active, id, ownerID(ctx))
	if err != nil {
		return fmt.Errorf("failed to change monitoring state: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r *Repository) DeleteWebsite(ctx context.Context, id int) error {
	query := `DELETE FROM websites WHERE id = $1 AND owner_id=$2;`
	res, err := r.db.ExecContext(ctx, query, id, ownerID(ctx))
	if err != nil {
		return fmt.Errorf("failed to delete website: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return fmt.Errorf("website not found")
	}
	return nil
}

func (r *Repository) GetCheckLogs(ctx context.Context, websiteID int, limit int) ([]CheckLog, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT id, website_id, status_code, response_time_ms, is_successful, error_message, checked_at, is_confirmation
	          FROM check_logs WHERE website_id = $1 AND EXISTS(SELECT 1 FROM websites WHERE id=$1 AND owner_id=$3) ORDER BY checked_at DESC LIMIT $2;`
	rows, err := r.db.QueryContext(ctx, query, websiteID, limit, ownerID(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to query check logs: %w", err)
	}
	defer rows.Close()

	var logs []CheckLog
	for rows.Next() {
		var l CheckLog
		if err := rows.Scan(&l.ID, &l.WebsiteID, &l.StatusCode, &l.ResponseTimeMS, &l.IsSuccessful, &l.ErrorMessage, &l.CheckedAt, &l.IsConfirmation); err != nil {
			return nil, fmt.Errorf("failed to scan check log: %w", err)
		}
		logs = append(logs, l)
	}
	return logs, nil
}

func (r *Repository) GetWebsiteStats(ctx context.Context, websiteID int) (*WebsiteStats, error) {
	query := `
	SELECT 
		COUNT(*) as total_checks,
		COUNT(CASE WHEN is_successful THEN TRUE END) as successful_checks,
		COALESCE(AVG(response_time_ms), 0) as avg_response_ms
	FROM check_logs 
	WHERE website_id = $1 AND NOT is_confirmation AND EXISTS(SELECT 1 FROM websites WHERE id=$1 AND owner_id=$2);
	`
	var stats WebsiteStats
	stats.WebsiteID = websiteID
	err := r.db.QueryRowContext(ctx, query, websiteID, ownerID(ctx)).Scan(&stats.TotalChecks, &stats.SuccessfulChecks, &stats.AvgResponseMS)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate stats: %w", err)
	}

	if stats.TotalChecks > 0 {
		stats.UptimePercentage = (float64(stats.SuccessfulChecks) / float64(stats.TotalChecks)) * 100.0
	} else {
		stats.UptimePercentage = 100.0
	}

	return &stats, nil
}
