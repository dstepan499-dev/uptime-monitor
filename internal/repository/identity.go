package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type ownerKey struct{}

var ErrMonitorLimit = errors.New("monitor limit reached")
var ErrEmailExists = errors.New("email already exists")

func WithOwner(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, ownerKey{}, id)
}
func ownerID(ctx context.Context) int64 { id, _ := ctx.Value(ownerKey{}).(int64); return id }

// Unscoped contexts are reserved for the internal scheduler, never HTTP requests.
func scope(ctx context.Context) (bool, int64) {
	id, ok := ctx.Value(ownerKey{}).(int64)
	return !ok, id
}

type Identity struct {
	ID        int64      `json:"-"`
	Email     string     `json:"email"`
	Guest     bool       `json:"guest"`
	ExpiresAt *time.Time `json:"expires_at"`
}

const identitySchema = `
CREATE TABLE IF NOT EXISTS owners (
 id BIGSERIAL PRIMARY KEY,
 email TEXT UNIQUE,
 password_hash TEXT,
 expires_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CHECK ((email IS NULL AND password_hash IS NULL) OR (email IS NOT NULL AND password_hash IS NOT NULL))
);
CREATE TABLE IF NOT EXISTS sessions (
 token_hash TEXT PRIMARY KEY,
 owner_id BIGINT NOT NULL REFERENCES owners(id) ON DELETE CASCADE,
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expiry_idx ON sessions(expires_at);
ALTER TABLE websites ADD COLUMN IF NOT EXISTS owner_id BIGINT REFERENCES owners(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS websites_owner_idx ON websites(owner_id);
`

func (r *Repository) InitIdentity(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, identitySchema)
	return err
}

// Existing monitors stay quarantined unless explicitly claimed by this bootstrap account.
func (r *Repository) ClaimLegacy(ctx context.Context, email, passwordHash string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM websites WHERE owner_id IS NULL`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return tx.Commit()
	}
	var id int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO owners(email,password_hash) VALUES($1,$2) ON CONFLICT(email) DO NOTHING RETURNING id`, email, passwordHash).Scan(&id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE websites SET owner_id=$1 WHERE owner_id IS NULL`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) ResolveSession(ctx context.Context, hash string) (*Identity, error) {
	var i Identity
	err := r.db.QueryRowContext(ctx, `SELECT o.id, COALESCE(o.email,''), o.email IS NULL, o.expires_at FROM owners o JOIN sessions s ON s.owner_id=o.id WHERE s.token_hash=$1 AND s.expires_at>now() AND (o.expires_at IS NULL OR o.expires_at>now())`, hash).Scan(&i.ID, &i.Email, &i.Guest, &i.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &i, err
}

func (r *Repository) CreateGuest(ctx context.Context, hash string) (*Identity, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	i := &Identity{Guest: true}
	err = tx.QueryRowContext(ctx, `INSERT INTO owners(expires_at) VALUES(now()+interval '7 days') RETURNING id,expires_at`).Scan(&i.ID, &i.ExpiresAt)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sessions VALUES($1,$2,$3)`, hash, i.ID, i.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return i, tx.Commit()
}

func (r *Repository) Credentials(ctx context.Context, email string) (int64, string, error) {
	var id int64
	var hash string
	err := r.db.QueryRowContext(ctx, `SELECT id,password_hash FROM owners WHERE email=$1`, email).Scan(&id, &hash)
	return id, hash, err
}

func (r *Repository) Register(ctx context.Context, id int64, email, password, newHash string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE owners SET email=$1,password_hash=$2,expires_at=NULL WHERE id=$3 AND email IS NULL AND expires_at>now()`, email, password, id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "owners_email_key" {
			return ErrEmailExists
		}
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE owner_id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO sessions VALUES($1,$2,now()+interval '30 days')`, newHash, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) LoginSession(ctx context.Context, id int64, oldHash, newHash, transferHash string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE sessions SET token_hash=$2, expires_at=LEAST(expires_at, now()+interval '1 hour') WHERE token_hash=$1`, oldHash, transferHash); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO sessions VALUES($1,$2,now()+interval '30 days')`, newHash, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) Logout(ctx context.Context, hash string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, hash)
	return err
}

// ImportGuest requires possession of the old guest session token and locks both owners.
func (r *Repository) ImportGuest(ctx context.Context, target int64, guestHash string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var guest int64
	err = tx.QueryRowContext(ctx, `SELECT o.id FROM owners o JOIN sessions s ON s.owner_id=o.id WHERE s.token_hash=$1 AND s.expires_at>now() AND o.email IS NULL AND o.expires_at>now()`, guestHash).Scan(&guest)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM owners WHERE id IN ($1,$2) ORDER BY id FOR UPDATE`, guest, target)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var count int
	var valid bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM owners o JOIN sessions s ON s.owner_id=o.id WHERE o.id=$1 AND o.email IS NULL AND o.expires_at>now() AND s.token_hash=$2 AND s.expires_at>now())`, guest, guestHash).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return sql.ErrNoRows
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM websites WHERE owner_id IN ($1,$2)`, guest, target).Scan(&count); err != nil {
		return err
	}
	if count > 10 {
		return errors.New("monitor limit reached")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE websites SET owner_id=$1 WHERE owner_id=$2`, target, guest); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM owners WHERE id=$1 AND email IS NULL`, guest); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) CleanupIdentities(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM owners WHERE id IN (SELECT id FROM owners WHERE expires_at<now() LIMIT 100); DELETE FROM sessions WHERE expires_at<now()`)
	return err
}
