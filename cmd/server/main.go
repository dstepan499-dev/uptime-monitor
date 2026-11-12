package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/api"
	"github.com/dstepan499-dev/uptime-monitor/internal/notifier"
	"github.com/dstepan499-dev/uptime-monitor/internal/pinger"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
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
	adminUser, adminPassword := os.Getenv("ADMIN_USER"), os.Getenv("ADMIN_PASSWORD")
	if databaseURL == "" || adminUser == "" || len(adminPassword) < 16 {
		log.Fatal("DATABASE_URL, ADMIN_USER and ADMIN_PASSWORD (at least 16 bytes) are required")
	}
	checkIntervalSec, _ := strconv.Atoi(getEnv("CHECK_INTERVAL_SECONDS", "30"))
	telegramBotToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	telegramChatID := os.Getenv("TELEGRAM_CHAT_ID")

	if checkIntervalSec <= 0 {
		checkIntervalSec = 30
	}

	// 1. Initialize Repository
	repo, err := repository.New(databaseURL)
	if err != nil {
		log.Fatalf("Failed to initialize repository: %v", err)
	}
	defer repo.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := repo.InitSchema(ctx); err != nil {
		log.Printf("Warning: Schema initialization error: %v", err)
	}
	cancel()

	// 2. Initialize Notifier
	notif := notifier.New(telegramBotToken, telegramChatID)
	if notif.IsEnabled() {
		log.Println("[Notifier] Telegram notification enabled")
	} else {
		log.Println("[Notifier] Telegram notification disabled (bot token or chat id missing)")
	}

	// 3. Initialize Pinger Engine
	engine := pinger.NewEngine(repo, notif)
	engineCtx, cancelEngine := context.WithCancel(context.Background())
	defer cancelEngine()

	go engine.Start(engineCtx, time.Duration(checkIntervalSec)*time.Second)

	// 4. Initialize HTTP API & Web Dashboard
	apiServer := api.NewServer(repo, engine)
	mux := http.NewServeMux()
	apiServer.RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           api.SecureHandler(mux, adminUser, adminPassword),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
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
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server forced to shutdown: %v", err)
	}

	log.Println("Uptime Monitor exited cleanly")
}
