package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/stesind/screentime/internal/agent"
)

var version = "dev"

func main() {
	cfgPath := flag.String("config", "/etc/screentime/agent.toml", "Pfad zur agent.toml")
	showVersion := flag.Bool("version", false, "Version anzeigen")
	flag.Parse()

	if *showVersion {
		fmt.Printf("screentime-agent %s\n", version)
		return
	}

	logger := log.New(os.Stdout, "[screentime-agent] ", log.LstdFlags)

	cfg, err := agent.LoadConfig(*cfgPath)
	if err != nil {
		logger.Fatalf("Konfiguration konnte nicht geladen werden: %v", err)
	}
	token, err := agent.LoadToken(cfg.TokenFile, logger)
	if err != nil {
		logger.Fatalf("Token konnte nicht geladen werden: %v", err)
	}

	state, err := agent.NewLocalState(cfg.StateDir, cfg.RuntimeDir)
	if err != nil {
		logger.Fatalf("Lokales Verzeichnis konnte nicht initialisiert werden: %v", err)
	}

	guard := agent.NewSafetyGuard(cfg.ManagedUsers, agent.NewOSUserResolver(), logger)
	managed := guard.ManagedUsersList()
	names := make([]string, 0, len(managed))
	for _, u := range managed {
		names = append(names, fmt.Sprintf("%s(uid=%d)", u.Username, u.UID))
	}
	logger.Printf("Starte screentime-agent %s (Server=%s, verwaltete Benutzer=%v)", version, cfg.ServerURL, names)

	enforcer, err := agent.NewEnforcer(
		guard,
		agent.NewLoginctlManager(),
		state,
		cfg.TickInterval(),
		cfg.CountTTY,
		logger,
		nil,
	)
	if err != nil {
		logger.Fatalf("Enforcer-Start fehlgeschlagen: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Enforce immediately on startup (Before=display-manager.service) using cached offline state.
	if err := enforcer.EnforceBoot(ctx); err != nil {
		logger.Printf("WARNUNG: Boot-Prüfung fehlgeschlagen: %v", err)
	}

	syncClient := agent.NewSyncClient(cfg.ServerURL, token, enforcer, logger)

	// Initial non-blocking policy fetch + persistent SSE push loop in background.
	go syncClient.RunSSELoop(ctx)

	// Periodic heartbeat loop (fallback + multi-PC usage sync).
	go func() {
		// Short initial delay so EnforceBoot + SSE connect settle first.
		hbTicker := time.NewTicker(cfg.HeartbeatInterval())
		defer hbTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-hbTicker.C:
				if err := syncClient.SendHeartbeat(ctx); err != nil {
					logger.Printf("Heartbeat offline/fehlgeschlagen (lokale Durchsetzung läuft weiter): %v", err)
				}
			}
		}
	}()

	// Local 10-second enforcement loop (never blocks on network!).
	tick := time.NewTicker(cfg.TickInterval())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Printf("screentime-agent wird beendet...")
			return
		case <-tick.C:
			if err := enforcer.Tick(ctx); err != nil {
				logger.Printf("WARNUNG: Tick-Fehler: %v", err)
			}
		}
	}
}
