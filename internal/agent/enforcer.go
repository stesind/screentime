package agent

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/stesind/screentime/internal/policy"
	"github.com/stesind/screentime/internal/protocol"
)

type lockTracker struct {
	blockedByAgent bool
	graceDeadline  time.Time
	terminated     bool
}

// Enforcer performs 100% local, offline-first tracking and enforcement (ADR 0002 & ADR 0004).
type Enforcer struct {
	mu           sync.Mutex
	guard        *SafetyGuard
	sessions     SessionManager
	state        *LocalState
	tickInterval time.Duration
	countTTY     bool
	logger       *log.Logger
	now          func() time.Time

	cachedPolicy *protocol.PolicyResponse
	currentDate  string
	usageSec     map[string]int
	lastTick     time.Time
	locks        map[string]*lockTracker
	activeUsers  []string
	lockedUsers  []string
}

// NewEnforcer loads cached state from disk and prepares local enforcement.
func NewEnforcer(guard *SafetyGuard, sessions SessionManager, state *LocalState, tickInterval time.Duration, countTTY bool, logger *log.Logger, nowFn func() time.Time) (*Enforcer, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	if logger == nil {
		logger = log.Default()
	}
	now := nowFn()
	today := now.Format("2006-01-02")

	cached, err := state.LoadPolicy()
	if err != nil {
		logger.Printf("WARNUNG: Gecachte policy.json unlesbar (%v) – starte ohne Cache", err)
	}
	usage, err := state.LoadUsage(today)
	if err != nil {
		logger.Printf("WARNUNG: Lokale usage-%s.json unlesbar (%v) – starte bei 0", today, err)
		usage = map[string]int{}
	}
	state.PruneOldUsage(now, 14)

	return &Enforcer{
		guard:        guard,
		sessions:     sessions,
		state:        state,
		tickInterval: tickInterval,
		countTTY:     countTTY,
		logger:       logger,
		now:          nowFn,
		cachedPolicy: cached,
		currentDate:  today,
		usageSec:     usage,
		locks:        map[string]*lockTracker{},
	}, nil
}

// PolicyVersion returns the currently cached policy version (0 if none cached yet).
func (e *Enforcer) PolicyVersion() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cachedPolicy == nil {
		return 0
	}
	return e.cachedPolicy.Version
}

// ApplyPolicy updates the cached policy atomically and triggers immediate local re-evaluation.
func (e *Enforcer) ApplyPolicy(ctx context.Context, pol protocol.PolicyResponse) error {
	if err := e.state.SavePolicy(pol); err != nil {
		return err
	}
	e.mu.Lock()
	cp := pol
	e.cachedPolicy = &cp
	e.mu.Unlock()

	// Re-evaluate immediately (without advancing usage delta) so bonus time & instant locks act in < 1s.
	return e.evaluateLocked(ctx, false)
}

// UpdateUsedElsewhere updates used_elsewhere_sec from a HeartbeatResponse without re-fetching full policy.
func (e *Enforcer) UpdateUsedElsewhere(date string, elsewhere map[string]int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cachedPolicy == nil || len(elsewhere) == 0 {
		return
	}
	changed := false
	for u, sec := range elsewhere {
		up, ok := e.cachedPolicy.Users[u]
		if !ok {
			continue
		}
		if up.UsedElsewhereSec != sec || (date != "" && e.cachedPolicy.Date != date) {
			up.UsedElsewhereSec = sec
			e.cachedPolicy.Users[u] = up
			changed = true
		}
	}
	if date != "" && e.cachedPolicy.Date != date {
		// Only align date if elsewhere came from the new day (bonus from old day must NOT carry over).
		for u, up := range e.cachedPolicy.Users {
			up.BonusMinToday = 0
			e.cachedPolicy.Users[u] = up
		}
		e.cachedPolicy.Date = date
		changed = true
	}
	if changed {
		_ = e.state.SavePolicy(*e.cachedPolicy)
	}
}

// BuildHeartbeatSnapshot returns the cumulative daily usage snapshot for POST /api/v1/client/heartbeat.
func (e *Enforcer) BuildHeartbeatSnapshot() protocol.HeartbeatRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	usageCopy := make(map[string]int, len(e.usageSec))
	for k, v := range e.usageSec {
		usageCopy[k] = v
	}
	activeCopy := append([]string(nil), e.activeUsers...)
	lockedCopy := append([]string(nil), e.lockedUsers...)
	return protocol.HeartbeatRequest{
		Date:        e.currentDate,
		UsageSec:    usageCopy,
		ActiveUsers: activeCopy,
		LockedUsers: lockedCopy,
	}
}

// EnforceBoot runs immediately on daemon startup (Before=display-manager.service)
// to recreate PAM /run/screentime/blocked/<uid> markers from cached policy before login.
func (e *Enforcer) EnforceBoot(ctx context.Context) error {
	return e.evaluateLocked(ctx, false)
}

// Tick runs one 10-second enforcement and accounting cycle.
func (e *Enforcer) Tick(ctx context.Context) error {
	return e.evaluateLocked(ctx, true)
}

func (e *Enforcer) evaluateLocked(ctx context.Context, countUsage bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.now()
	today := now.Format("2006-01-02")

	// 1. Day rollover handling (local clock crossed midnight).
	if today != e.currentDate {
		e.logger.Printf("Tageswechsel erkannt (%s -> %s): setze lokalen Tageszähler zurück", e.currentDate, today)
		e.currentDate = today
		e.usageSec = map[string]int{}
		e.locks = map[string]*lockTracker{}
		_ = e.state.SaveUsage(today, e.usageSec)
		e.state.PruneOldUsage(now, 14)
	}

	// 2. Calculate elapsed delta since last counting tick, capped at 2 * tickInterval
	// so system suspend/hibernate is never counted as active usage (ADR 0004).
	deltaSec := 0
	if countUsage {
		if !e.lastTick.IsZero() {
			elapsed := now.Sub(e.lastTick)
			maxDelta := 2 * e.tickInterval
			if elapsed > maxDelta {
				elapsed = maxDelta
			}
			if elapsed > 0 {
				deltaSec = int(elapsed.Round(time.Second).Seconds())
			}
		} else {
			deltaSec = int(e.tickInterval.Seconds())
		}
		e.lastTick = now
	}

	// 3. Query current sessions via SessionManager (loginctl).
	var allSessions []Session
	if e.sessions != nil {
		list, err := e.sessions.ListSessions(ctx)
		if err != nil {
			e.logger.Printf("WARNUNG: loginctl list-sessions fehlgeschlagen: %v", err)
		} else {
			allSessions = list
		}
	}

	// Group graphical sessions by username.
	sessionsByUser := map[string][]Session{}
	for _, sess := range allSessions {
		if sess.IsGraphical(e.countTTY) {
			sessionsByUser[sess.Username] = append(sessionsByUser[sess.Username], sess)
		}
	}

	managedUsers := e.guard.ManagedUsersList()
	sort.Slice(managedUsers, func(i, j int) bool { return managedUsers[i].Username < managedUsers[j].Username })

	usageChanged := false
	activeUsers := make([]string, 0)
	lockedUsers := make([]string, 0)

	for _, uinfo := range managedUsers {
		username := uinfo.Username
		userSessions := sessionsByUser[username]

		tracker := e.locks[username]
		if tracker == nil {
			tracker = &lockTracker{}
			e.locks[username] = tracker
		}

		// Determine if user has an active unlocked desktop session right now.
		isCountingActive := false
		for _, sess := range userSessions {
			if sess.IsCountingActive(e.countTTY) {
				isCountingActive = true
				break
			}
		}

		// ADR 0004: Do NOT count usage if already locked/blocked by the agent
		// (prevents Wayland lockers like hyprlock/swaylock without LockedHint from draining time).
		if countUsage && isCountingActive && !tracker.blockedByAgent && deltaSec > 0 {
			e.usageSec[username] += deltaSec
			usageChanged = true
		}
		if isCountingActive && !tracker.blockedByAgent {
			activeUsers = append(activeUsers, username)
		}

		// If no policy has ever been cached yet, fail open and remove any stale block marker.
		if e.cachedPolicy == nil {
			_ = e.state.SetBlocked(uinfo.UID, false, "")
			continue
		}
		up, hasPolicy := e.cachedPolicy.Users[username]
		if !hasPolicy {
			_ = e.state.SetBlocked(uinfo.UID, false, "")
			continue
		}

		dec := policy.Evaluate(up, e.cachedPolicy.Date, e.usageSec[username], now)
		graceRemainingSec := 0

		if !dec.Allowed {
			lockedUsers = append(lockedUsers, username)
			if err := e.state.SetBlocked(uinfo.UID, true, string(dec.Reason)); err != nil {
				e.logger.Printf("FEHLER: PAM-Sperrdatei für %s (UID %d) konnte nicht geschrieben werden: %v", username, uinfo.UID, err)
			}

			if !tracker.blockedByAgent {
				tracker.blockedByAgent = true
				tracker.terminated = false
				grace := time.Duration(up.GraceMinutes) * time.Minute
				if grace < 0 {
					grace = 0
				}
				tracker.graceDeadline = now.Add(grace)
				e.logger.Printf("Sperre aktiv für %s (Grund: %s, Karenzzeit: %d Min)", username, dec.Reason, up.GraceMinutes)
			}

			if len(userSessions) > 0 && e.sessions != nil {
				if !now.Before(tracker.graceDeadline) {
					// Grace period elapsed (or 0): terminate all graphical sessions.
					for _, sess := range userSessions {
						if err := e.sessions.TerminateSession(ctx, sess.ID); err != nil {
							e.logger.Printf("WARNUNG: terminate-session %s (%s): %v", sess.ID, username, err)
						}
					}
					tracker.terminated = true
				} else {
					graceRemainingSec = int(tracker.graceDeadline.Sub(now).Seconds())
					if graceRemainingSec < 1 {
						graceRemainingSec = 1
					}
					// Lock all open sessions (re-locks on every tick if user unlocks manually during grace).
					for _, sess := range userSessions {
						if err := e.sessions.LockSession(ctx, sess.ID); err != nil {
							e.logger.Printf("WARNUNG: lock-session %s (%s): %v", sess.ID, username, err)
						}
					}
				}
			}
		} else {
			// User is allowed: clear block marker and unlock if previously locked by agent.
			wasBlocked := tracker.blockedByAgent
			tracker.blockedByAgent = false
			tracker.graceDeadline = time.Time{}
			tracker.terminated = false

			if err := e.state.SetBlocked(uinfo.UID, false, ""); err != nil {
				e.logger.Printf("WARNUNG: PAM-Sperrdatei für %s konnte nicht entfernt werden: %v", username, err)
			}
			if wasBlocked {
				e.logger.Printf("Sperre aufgehoben für %s (Restzeit: %ds)", username, dec.RemainingSec)
				if e.sessions != nil {
					for _, sess := range userSessions {
						if err := e.sessions.UnlockSession(ctx, sess.ID); err != nil {
							e.logger.Printf("WARNUNG: unlock-session %s (%s): %v", sess.ID, username, err)
						}
					}
				}
			}
		}

		// Write status file for unprivileged user desktop notifier (ADR 0003 & ADR 0004).
		statusFile := protocol.UserStatusFile{
			Username:          username,
			UID:               uinfo.UID,
			Date:              today,
			Allowed:           dec.Allowed,
			Reason:            string(dec.Reason),
			RemainingSec:      dec.RemainingSec,
			DailyLimitSec:     dec.DailyLimitSec,
			DailyUsedSec:      dec.DailyTotalUsedSec,
			BonusMinToday:     dec.EffectiveBonusMin,
			GraceRemainingSec: graceRemainingSec,
			NextWindowStart:   dec.NextWindowStart,
			UpdatedAt:         now,
		}
		if err := e.state.WriteUserStatus(statusFile); err != nil {
			e.logger.Printf("WARNUNG: Statusdatei für %s konnte nicht geschrieben werden: %v", username, err)
		}
	}

	e.activeUsers = activeUsers
	e.lockedUsers = lockedUsers

	if usageChanged {
		if err := e.state.SaveUsage(today, e.usageSec); err != nil {
			e.logger.Printf("WARNUNG: Lokaler Tagesverbrauch konnte nicht gespeichert werden: %v", err)
		}
	}

	return nil
}
