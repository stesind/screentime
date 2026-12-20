package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

// SyncClient handles HTTPS communication (policy fetch, heartbeat, SSE push) with screentime-server.
// Network errors never halt local enforcement (ADR 0002).
type SyncClient struct {
	serverURL      string
	token          string
	httpClient     *http.Client
	sseClient      *http.Client
	sseReadTimeout time.Duration
	enforcer       *Enforcer
	logger         *log.Logger
}

// NewSyncClient creates a new SyncClient.
func NewSyncClient(serverURL, token string, enforcer *Enforcer, logger *log.Logger) *SyncClient {
	if logger == nil {
		logger = log.Default()
	}
	return &SyncClient{
		serverURL: strings.TrimRight(serverURL, "/"),
		token:     token,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		sseClient: &http.Client{
			// No total request timeout; per-read liveness is enforced via sseReadTimeout watchdog.
			Timeout: 0,
		},
		sseReadTimeout: 65 * time.Second, // > 25s server keepalive ": ping"
		enforcer:       enforcer,
		logger:         logger,
	}
}

// FetchPolicy fetches GET /api/v1/client/policy and applies it immediately.
func (c *SyncClient) FetchPolicy(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.serverURL+"/api/v1/client/policy", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("policy HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var pol protocol.PolicyResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&pol); err != nil {
		return fmt.Errorf("decode policy: %w", err)
	}
	if err := c.enforcer.ApplyPolicy(ctx, pol); err != nil {
		return fmt.Errorf("apply policy: %w", err)
	}
	c.logger.Printf("Policy v%d erfolgreich synchronisiert (%d Benutzer)", pol.Version, len(pol.Users))
	return nil
}

// SendHeartbeat posts cumulative daily usage and triggers FetchPolicy if policy_version changed.
func (c *SyncClient) SendHeartbeat(ctx context.Context) error {
	snap := c.enforcer.BuildHeartbeatSnapshot()
	payload, err := json.Marshal(snap)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.serverURL+"/api/v1/client/heartbeat", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("heartbeat HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var hbResp protocol.HeartbeatResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&hbResp); err != nil {
		return fmt.Errorf("decode heartbeat response: %w", err)
	}

	c.enforcer.UpdateUsedElsewhere(hbResp.Date, hbResp.UsedElsewhereSec)

	if hbResp.PolicyVersion != c.enforcer.PolicyVersion() {
		return c.FetchPolicy(ctx)
	}
	return nil
}

// RunSSELoop maintains a persistent SSE connection with explicit read-timeout watchdog
// and exponential backoff (5s -> 10s -> 30s -> 60s) on disconnect.
func (c *SyncClient) RunSSELoop(ctx context.Context) {
	backoffs := []time.Duration{5 * time.Second, 10 * time.Second, 30 * time.Second, 60 * time.Second}
	attempt := 0

	for {
		if ctx.Err() != nil {
			return
		}
		connected, err := c.consumeSSEOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if connected {
			attempt = 0
		}
		delay := backoffs[min(attempt, len(backoffs)-1)]
		if attempt < len(backoffs)-1 {
			attempt++
		}
		c.logger.Printf("SSE-Verbindung getrennt (%v), erneuter Versuch in %v", err, delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *SyncClient) consumeSSEOnce(parentCtx context.Context) (bool, error) {
	streamCtx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, c.serverURL+"/api/v1/client/events", nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := c.sseClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("SSE HTTP %d", resp.StatusCode)
	}

	// Sync once immediately after SSE connects so we never miss updates from an offline period.
	if err := c.FetchPolicy(parentCtx); err != nil {
		c.logger.Printf("WARNUNG: Policy-Sync nach SSE-Connect fehlgeschlagen: %v", err)
	}

	// Watchdog cancels streamCtx if no bytes (not even ": ping") arrive within sseReadTimeout.
	// This guarantees silent Wi-Fi drops are always detected promptly.
	activityCh := make(chan struct{}, 1)
	go func() {
		timer := time.NewTimer(c.sseReadTimeout)
		defer timer.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-activityCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(c.sseReadTimeout)
			case <-timer.C:
				cancel()
				return
			}
		}
	}()

	scanner := bufio.NewScanner(resp.Body)
	var eventName string
	for scanner.Scan() {
		select {
		case activityCh <- struct{}{}:
		default:
		}
		line := scanner.Text()
		if line == "" {
			if eventName == "policy_changed" {
				if err := c.FetchPolicy(parentCtx); err != nil {
					c.logger.Printf("WARNUNG: Policy-Abruf nach SSE-Event fehlgeschlagen: %v", err)
				}
			}
			eventName = ""
			continue
		}
		if strings.HasPrefix(line, ":") {
			// Server keepalive comment (": ping" / ": connected")
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
	}
	if err := scanner.Err(); err != nil {
		return true, err
	}
	if streamCtx.Err() != nil && parentCtx.Err() == nil {
		return true, fmt.Errorf("SSE read timeout (%v ohne Keepalive)", c.sseReadTimeout)
	}
	return true, io.EOF
}
