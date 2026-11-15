package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestIdentityPostgres(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to a dedicated test database")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	schema := fmt.Sprintf("auth_test_%d", time.Now().UnixNano())
	if _, err = db.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
	if _, err = db.ExecContext(ctx, `SET search_path TO `+schema); err != nil {
		t.Fatal(err)
	}
	r := &Repository{db: db}
	if err = r.InitSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO websites(name,url) VALUES('legacy','https://example.com')`); err != nil {
		t.Fatal(err)
	}
	if err = r.InitIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.InitIdentity(ctx); err != nil {
		t.Fatal("migration not idempotent", err)
	}
	a, err := r.CreateGuest(ctx, "guest-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.CreateGuest(ctx, "guest-b")
	if err != nil {
		t.Fatal(err)
	}
	ca, cb := WithOwner(ctx, a.ID), WithOwner(ctx, b.ID)
	if sites, err := r.GetAllWebsites(ca); err != nil || len(sites) != 0 {
		t.Fatal("legacy data exposed", err)
	}
	w := &Website{Name: "private", URL: "https://example.com", IntervalSeconds: 60, TimeoutSeconds: 5, RequiredKeyword: "Catalog", ForbiddenKeyword: "Database error"}
	if err = r.CreateWebsite(ca, w); err != nil {
		t.Fatal(err)
	}
	if site, err := r.GetWebsiteByID(ca, w.ID); err != nil || site == nil || site.RequiredKeyword != w.RequiredKeyword || site.ForbiddenKeyword != w.ForbiddenKeyword {
		t.Fatal("content settings did not round trip", err)
	}
	for n := 0; n < 2; n++ {
		if err = r.CreateWebsite(ca, &Website{Name: "extra", URL: w.URL}); err != nil {
			t.Fatal(err)
		}
	}
	if err = r.CreateWebsite(ca, &Website{Name: "over", URL: w.URL}); !errors.Is(err, ErrMonitorLimit) {
		t.Fatal("guest quota", err)
	}
	if site, err := r.GetWebsiteByID(cb, w.ID); err != nil || site != nil {
		t.Fatal("foreign site exposed", err)
	}
	if err = r.UpdateWebsite(cb, w); err == nil {
		t.Fatal("foreign update")
	}
	if err = r.DeleteWebsite(cb, w.ID); err == nil {
		t.Fatal("foreign delete")
	}
	if err = r.SetWebsiteActive(cb, w.ID, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("foreign pause", err)
	}
	if err = r.SaveCheckLogs(ctx, &CheckLog{WebsiteID: w.ID, IsSuccessful: true, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = r.SaveCheckLogs(ctx, &CheckLog{WebsiteID: w.ID, IsSuccessful: false, IsConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if stats, err := r.GetWebsiteStats(ca, w.ID); err != nil || stats.TotalChecks != 1 || stats.SuccessfulChecks != 1 {
		t.Fatal("confirmation must not affect uptime", err)
	}
	code := 200
	if err = r.UpdateWebsiteStatus(ctx, w.ID, &code, nil); err != nil {
		t.Fatal(err)
	}
	if site, err := r.GetWebsiteByID(ca, w.ID); err != nil || site == nil || site.LastSuccessful == nil || *site.LastSuccessful {
		t.Fatal("HTTP 200 failure outcome was not persisted", err)
	}
	if logs, err := r.GetCheckLogs(cb, w.ID, 50); err != nil || len(logs) != 0 {
		t.Fatal("foreign history", err)
	}
	if stats, err := r.GetWebsiteStats(cb, w.ID); err != nil || stats.TotalChecks != 0 {
		t.Fatal("foreign stats", err)
	}
	if err = r.Register(ca, a.ID, "user@example.com", "hashed-password", "account-token"); err != nil {
		t.Fatal(err)
	}
	if identity, err := r.ResolveSession(ctx, "guest-a"); err != nil || identity != nil {
		t.Fatal("guest token survives registration", err)
	}
	if identity, err := r.ResolveSession(ctx, "account-token"); err != nil || identity == nil || identity.Guest {
		t.Fatal("account missing", err)
	}
	if err = r.Register(cb, b.ID, "user@example.com", "other-hash", "duplicate-token"); !errors.Is(err, ErrEmailExists) {
		t.Fatal("expected email conflict", err)
	}
	if identity, err := r.ResolveSession(ctx, "guest-b"); err != nil || identity == nil || !identity.Guest {
		t.Fatal("failed registration not rolled back", err)
	}
	guestSite := &Website{Name: "import", URL: w.URL}
	if err = r.CreateWebsite(cb, guestSite); err != nil {
		t.Fatal(err)
	}
	if err = r.SaveCheckLogs(ctx, &CheckLog{WebsiteID: guestSite.ID, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = r.LoginSession(ctx, a.ID, "guest-b", "second-login", "transfer-token"); err != nil {
		t.Fatal(err)
	}
	if identity, _ := r.ResolveSession(ctx, "guest-b"); identity != nil {
		t.Fatal("old guest token valid")
	}
	if err = r.ImportGuest(ca, a.ID, "transfer-token"); err != nil {
		t.Fatal(err)
	}
	if site, err := r.GetWebsiteByID(ca, guestSite.ID); err != nil || site == nil {
		t.Fatal("import missing", err)
	}
	if logs, err := r.GetCheckLogs(ca, guestSite.ID, 50); err != nil || len(logs) != 1 {
		t.Fatal("history lost", err)
	}
	if err = r.ImportGuest(ca, a.ID, "transfer-token"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("import replay", err)
	}
	c, err := r.CreateGuest(ctx, "expiring")
	if err != nil {
		t.Fatal(err)
	}
	expiredSite := &Website{Name: "expired", URL: w.URL}
	if err = r.CreateWebsite(WithOwner(ctx, c.ID), expiredSite); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `UPDATE owners SET expires_at=now()-interval '1 second' WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if identity, _ := r.ResolveSession(ctx, "expiring"); identity != nil {
		t.Fatal("expired guest accepted")
	}
	active, err := r.GetActiveWebsites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range active {
		if site.ID == expiredSite.ID || site.Name == "legacy" {
			t.Fatal("expired or unowned site scheduled")
		}
	}
	if err = r.CleanupIdentities(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM websites WHERE id=$1`, expiredSite.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("guest cleanup", err)
	}
	if err = r.ClaimLegacy(ctx, "legacy@example.com", "legacy-hash"); err != nil {
		t.Fatal(err)
	}
	if err = r.ClaimLegacy(ctx, "legacy@example.com", "unchanged"); err != nil {
		t.Fatal("legacy migration not repeatable", err)
	}
}
