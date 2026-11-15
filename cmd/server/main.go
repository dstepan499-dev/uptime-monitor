package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/mail"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/api"
	"github.com/dstepan499-dev/uptime-monitor/internal/notifier"
	"github.com/dstepan499-dev/uptime-monitor/internal/pinger"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
	"golang.org/x/crypto/bcrypt"
)

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func main() {
	log.Println("Starting Uptime Monitor Service...")

	port := getEnv("PORT", "8080")
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	secureCookies, err := strconv.ParseBool(getEnv("COOKIE_SECURE", "true"))
	if err != nil {
		log.Fatal("COOKIE_SECURE must be true or false")
	}
	schedulerSeconds, err := strconv.Atoi(getEnv("SCHEDULER_POLL_SECONDS", "1"))
	if err != nil || schedulerSeconds < 1 || schedulerSeconds > 60 {
		log.Fatal("SCHEDULER_POLL_SECONDS must be 1–60")
	}
	retentionDays, err := strconv.Atoi(getEnv("HISTORY_RETENTION_DAYS", "90"))
	if err != nil || retentionDays < 0 || retentionDays > 36500 {
		log.Fatal("HISTORY_RETENTION_DAYS must be 0–36500")
	}

	// 1. Initialize Repository
	repo, err := repository.New(databaseURL)
	if err != nil {
		log.Fatalf("Failed to initialize repository: %v", err)
	}
	defer repo.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := repo.InitSchema(ctx); err != nil {
		log.Fatalf("Schema initialization error: %v", err)
	}
	if err := repo.InitIdentity(ctx); err != nil {
		log.Fatalf("Identity schema initialization error: %v", err)
	}
	legacyEmail := strings.ToLower(strings.TrimSpace(os.Getenv("LEGACY_OWNER_EMAIL")))
	legacyPassword := os.Getenv("LEGACY_OWNER_PASSWORD")
	if legacyEmail != "" || legacyPassword != "" {
		address, parseErr := mail.ParseAddress(legacyEmail)
		if parseErr != nil || address.Address != legacyEmail || len(legacyPassword) < 12 || len(legacyPassword) > 72 {
			log.Fatal("Set a valid LEGACY_OWNER_EMAIL and LEGACY_OWNER_PASSWORD of 12–72 bytes")
		}
		hash, hashErr := bcrypt.GenerateFromPassword([]byte(legacyPassword), bcrypt.DefaultCost)
		if hashErr != nil {
			log.Fatal("Legacy password hashing failed")
		}
		if err := repo.ClaimLegacy(ctx, legacyEmail, string(hash)); err != nil {
			log.Fatalf("Legacy ownership migration failed (email must be a new account): %v", err)
		}
	}
	cancel()

	// 2. Initialize Notifier
	// Never forward private multi-user monitor data to the old shared Telegram chat.
	notif := notifier.New("", "")

	// 3. Initialize Pinger Engine
	engine := pinger.NewEngine(repo, notif)
	engineCtx, cancelEngine := context.WithCancel(context.Background())
	defer cancelEngine()

	var background sync.WaitGroup
	background.Add(3)
	go func() { defer background.Done(); engine.Start(engineCtx, time.Duration(schedulerSeconds)*time.Second) }()
	go func() { defer background.Done(); repository.RunRetention(engineCtx, repo, retentionDays) }()
	go func() {
		defer background.Done()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			cleanupCtx, cleanupCancel := context.WithTimeout(engineCtx, time.Minute)
			if err := repo.CleanupIdentities(cleanupCtx); err != nil {
				log.Printf("Identity cleanup failed: %v", err)
			}
			cleanupCancel()
			select {
			case <-engineCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	// 4. Initialize HTTP API & Web Dashboard
	apiServer := api.NewServer(repo, engine)
	mux := http.NewServeMux()
	apiServer.RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           api.NewAuth(repo, secureCookies).Handler(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      50 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("Server listening on http://0.0.0.0:%s", port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Graceful Shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down Uptime Monitor...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	engine.Stop()
	cancelEngine()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server forced to shutdown: %v", err)
	}

	background.Wait()
	log.Println("Uptime Monitor exited cleanly")
}
