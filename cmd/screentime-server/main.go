package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/stesind/screentime/internal/server"
)

var version = "dev"

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes"
}

func main() {
	showVersion := flag.Bool("version", false, "Version anzeigen")
	healthcheck := flag.Bool("healthcheck", false, "Lokalen /healthz-Check ausführen und beenden")
	flag.Parse()

	if *showVersion {
		fmt.Printf("screentime-server %s\n", version)
		return
	}

	listenAddr := envOr("SCREENTIME_LISTEN_ADDR", ":8080")
	if *healthcheck {
		hcURL := "http://127.0.0.1" + listenAddr + "/healthz"
		if !strings.HasPrefix(listenAddr, ":") {
			hcURL = "http://" + listenAddr + "/healthz"
		}
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(hcURL)
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}

	logger := log.New(os.Stdout, "[screentime-server] ", log.LstdFlags)

	dataDir := envOr("SCREENTIME_DATA_DIR", "/data")
	tzName := envOr("SCREENTIME_TZ", envOr("TZ", "Europe/Berlin"))
	trustProxy := envBool("SCREENTIME_TRUST_PROXY", true)

	loc, err := time.LoadLocation(tzName)
	if err != nil {
		logger.Fatalf("Ungültige Zeitzone %q: %v", tzName, err)
	}

	dbPath := filepath.Join(dataDir, "screentime.db")
	store, err := server.OpenStore(dbPath)
	if err != nil {
		logger.Fatalf("Datenbank konnte nicht geöffnet werden (%s): %v", dbPath, err)
	}
	defer store.Close()

	// Optional headless admin bootstrap via environment variables (only if no admin exists yet).
	if initUser := strings.TrimSpace(os.Getenv("SCREENTIME_ADMIN_USER")); initUser != "" {
		initPass := os.Getenv("SCREENTIME_ADMIN_PASSWORD")
		if count, err := store.AdminCount(); err == nil && count == 0 {
			hash, err := server.HashPassword(initPass)
			if err != nil {
				logger.Fatalf("SCREENTIME_ADMIN_PASSWORD ungültig: %v", err)
			}
			if err := store.CreateAdmin(initUser, hash); err != nil {
				logger.Fatalf("Admin-Bootstrap fehlgeschlagen: %v", err)
			}
			logger.Printf("Initiales Eltern-Konto %q via Umgebungsvariable angelegt.", initUser)
		}
	}

	var mailer server.Mailer
	publicURL := ""
	if smtpHost := strings.TrimSpace(os.Getenv("SCREENTIME_SMTP_HOST")); smtpHost != "" {
		port := 587
		if rawPort := strings.TrimSpace(os.Getenv("SCREENTIME_SMTP_PORT")); rawPort != "" {
			p, err := strconv.Atoi(rawPort)
			if err != nil {
				logger.Fatalf("Ungültiger SCREENTIME_SMTP_PORT %q", rawPort)
			}
			port = p
		}
		publicURL, err = server.NormalizePublicURL(os.Getenv("SCREENTIME_PUBLIC_URL"))
		if err != nil {
			logger.Fatalf("SCREENTIME_PUBLIC_URL fehlt oder ist ungültig: %v", err)
		}
		smtpMailer, err := server.NewSMTPMailer(server.SMTPConfig{
			Host:     smtpHost,
			Port:     port,
			Username: strings.TrimSpace(os.Getenv("SCREENTIME_SMTP_USER")),
			Password: os.Getenv("SCREENTIME_SMTP_PASSWORD"),
			From:     strings.TrimSpace(os.Getenv("SCREENTIME_SMTP_FROM")),
			TLS:      envOr("SCREENTIME_SMTP_TLS", "starttls"),
		})
		if err != nil {
			logger.Fatalf("Ungültige SMTP-Konfiguration: %v", err)
		}
		mailer = smtpMailer
		logger.Printf("E-Mail-Versand aktiviert (SMTP=%s:%d, TLS=%s, PublicURL=%s)", smtpHost, port, envOr("SCREENTIME_SMTP_TLS", "starttls"), publicURL)
	}

	srv, err := server.New(store, server.Config{
		Location:   loc,
		TrustProxy: trustProxy,
		Logger:     logger,
		Mailer:     mailer,
		PublicURL:  publicURL,
	})
	if err != nil {
		logger.Fatalf("Server-Initialisierung fehlgeschlagen: %v", err)
	}

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally 0 so long-lived SSE streams are not cut off.
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Printf("Starte screentime-server %s auf %s (TZ=%s, DB=%s, TrustProxy=%v)", version, listenAddr, loc, dbPath, trustProxy)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("HTTP-Server-Fehler: %v", err)
		}
	}()

	<-ctx.Done()
	logger.Printf("Fahre Server herunter...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
