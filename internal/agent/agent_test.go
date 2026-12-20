package agent

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

type fakeResolver struct {
	users map[string]UserInfo
}

func (f fakeResolver) Lookup(username string) (UserInfo, error) {
	u, ok := f.users[username]
	if !ok {
		return UserInfo{}, os.ErrNotExist
	}
	return u, nil
}

type fakeSessionManager struct {
	sessions   []Session
	locked     []string
	unlocked   []string
	terminated []string
}

func (m *fakeSessionManager) ListSessions(ctx context.Context) ([]Session, error) {
	return append([]Session(nil), m.sessions...), nil
}

func (m *fakeSessionManager) LockSession(ctx context.Context, id string) error {
	m.locked = append(m.locked, id)
	return nil
}

func (m *fakeSessionManager) UnlockSession(ctx context.Context, id string) error {
	m.unlocked = append(m.unlocked, id)
	return nil
}

func (m *fakeSessionManager) TerminateSession(ctx context.Context, id string) error {
	m.terminated = append(m.terminated, id)
	return nil
}

func TestSafetyGuardProtectsAdminAndSystemUsers(t *testing.T) {
	resolver := fakeResolver{users: map[string]UserInfo{
		"root":    {Username: "root", UID: 0, Groups: []string{"root"}},
		"sysuser": {Username: "sysuser", UID: 999, Groups: []string{"sysuser"}},
		"wheeladm": {Username: "wheeladm", UID: 1000, Groups: []string{"wheeladm", "wheel"}},
		"ubuadm":   {Username: "ubuadm", UID: 1001, Groups: []string{"ubuadm", "sudo"}},
		"macadm":   {Username: "macadm", UID: 1002, Groups: []string{"macadm", "admin"}},
		"lisa":     {Username: "lisa", UID: 1003, Groups: []string{"lisa", "users"}},
		"max":      {Username: "max", UID: 1004, Groups: []string{"max"}},
	}}

	// Even if someone mistakenly puts root, wheel, sudo, admin into managed_users, SafetyGuard MUST refuse them!
	guard := NewSafetyGuard(
		[]string{"root", "sysuser", "wheeladm", "ubuadm", "macadm", "lisa"},
		resolver,
		log.New(io.Discard, "", 0),
	)

	for _, protected := range []string{"root", "sysuser", "wheeladm", "ubuadm", "macadm", "max"} {
		if _, ok := guard.CheckManaged(protected); ok {
			t.Fatalf("user %q MUST NOT be manageable", protected)
		}
	}
	info, ok := guard.CheckManaged("lisa")
	if !ok || info.UID != 1003 {
		t.Fatalf("expected lisa (UID 1003) to be manageable, got ok=%v info=%+v", ok, info)
	}
}

func TestEnforcerOfflineTwoStageLockAndBonusUnlock(t *testing.T) {
	tmp := t.TempDir()
	state, err := NewLocalState(filepath.Join(tmp, "state"), filepath.Join(tmp, "run"))
	if err != nil {
		t.Fatalf("NewLocalState: %v", err)
	}

	resolver := fakeResolver{users: map[string]UserInfo{
		"lisa": {Username: "lisa", UID: 1003, Groups: []string{"lisa"}},
	}}
	guard := NewSafetyGuard([]string{"lisa"}, resolver, log.New(io.Discard, "", 0))
	sm := &fakeSessionManager{
		sessions: []Session{{
			ID: "2", UID: 1003, Username: "lisa", Type: "wayland", State: "active", Active: true,
		}},
	}

	// Monday 2026-12-21 16:00:00
	loc := time.FixedZone("CET", 3600)
	curTime := time.Date(2026, 12, 21, 16, 0, 0, 0, loc)

	enf, err := NewEnforcer(guard, sm, state, 10*time.Second, false, log.New(io.Discard, "", 0), func() time.Time {
		return curTime
	})
	if err != nil {
		t.Fatalf("NewEnforcer: %v", err)
	}

	// Apply policy: 1 minute limit on Monday, 2 minute grace period.
	pol := protocol.PolicyResponse{
		Version: 1,
		Date:    "2026-12-21",
		Users: map[string]protocol.UserPolicy{
			"lisa": {
				ProfileID:      "lisa",
				DailyLimitsMin: map[string]int{"mon": 1}, // 60s
				GraceMinutes:   2,
			},
		},
	}
	if err := enf.ApplyPolicy(context.Background(), pol); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}

	// 6 ticks of 10s = 60s usage -> limit reached on tick 6.
	for i := 0; i < 6; i++ {
		if i > 0 {
			curTime = curTime.Add(10 * time.Second)
		}
		if err := enf.Tick(context.Background()); err != nil {
			t.Fatalf("Tick %d: %v", i, err)
		}
	}

	// PAM block file must exist and LockSession must have been called, NOT TerminateSession yet.
	blockFile := filepath.Join(tmp, "run", "blocked", "1003")
	if _, err := os.Stat(blockFile); err != nil {
		t.Fatalf("expected PAM block file to exist: %v", err)
	}
	if len(sm.locked) != 1 {
		t.Fatalf("expected 1 LockSession call, got %d", len(sm.locked))
	}
	if len(sm.terminated) != 0 {
		t.Fatalf("expected 0 TerminateSession calls during grace period, got %d", len(sm.terminated))
	}

	// Even if screen locker does not set LockedHint, usage must NOT keep increasing while blocked.
	curTime = curTime.Add(10 * time.Second)
	_ = enf.Tick(context.Background())
	snap := enf.BuildHeartbeatSnapshot()
	if snap.UsageSec["lisa"] != 60 {
		t.Fatalf("expected usage frozen at 60s while locked, got %d", snap.UsageSec["lisa"])
	}
	// Still in grace period -> re-locked on tick, not terminated yet.
	if len(sm.locked) != 2 || len(sm.terminated) != 0 {
		t.Fatalf("expected re-lock during grace without terminate, locked=%d term=%d", len(sm.locked), len(sm.terminated))
	}

	// Parent pushes +15 min bonus during grace period -> unlocks immediately!
	pol.Version = 2
	u := pol.Users["lisa"]
	u.BonusMinToday = 15
	pol.Users["lisa"] = u
	if err := enf.ApplyPolicy(context.Background(), pol); err != nil {
		t.Fatalf("ApplyPolicy bonus: %v", err)
	}
	if _, err := os.Stat(blockFile); !os.IsNotExist(err) {
		t.Fatalf("expected PAM block file removed after bonus, err=%v", err)
	}
	if len(sm.unlocked) != 1 {
		t.Fatalf("expected UnlockSession called once on bonus, got %d", len(sm.unlocked))
	}

	// Now simulate manual lock + grace period expiration -> TerminateSession must fire.
	lockUntil := curTime.Add(2 * time.Hour)
	pol.Version = 3
	u = pol.Users["lisa"]
	u.LockedUntil = &lockUntil
	pol.Users["lisa"] = u
	_ = enf.ApplyPolicy(context.Background(), pol)

	// Advance past 2 minute grace period.
	curTime = curTime.Add(2*time.Minute + 5*time.Second)
	_ = enf.Tick(context.Background())
	if len(sm.terminated) != 1 {
		t.Fatalf("expected TerminateSession after grace period, got %d", len(sm.terminated))
	}
}

func TestEnforcerSuspendDeltaCap(t *testing.T) {
	tmp := t.TempDir()
	state, _ := NewLocalState(filepath.Join(tmp, "state"), filepath.Join(tmp, "run"))
	resolver := fakeResolver{users: map[string]UserInfo{
		"lisa": {Username: "lisa", UID: 1003, Groups: []string{"lisa"}},
	}}
	guard := NewSafetyGuard([]string{"lisa"}, resolver, log.New(io.Discard, "", 0))
	sm := &fakeSessionManager{
		sessions: []Session{{ID: "2", UID: 1003, Username: "lisa", Type: "x11", State: "active", Active: true}},
	}
	loc := time.FixedZone("CET", 3600)
	curTime := time.Date(2026, 12, 21, 16, 0, 0, 0, loc)

	enf, _ := NewEnforcer(guard, sm, state, 10*time.Second, false, log.New(io.Discard, "", 0), func() time.Time {
		return curTime
	})

	// First tick counts 10s.
	_ = enf.Tick(context.Background())
	// Laptop suspends for 2 hours (within same day).
	curTime = curTime.Add(2 * time.Hour)
	_ = enf.Tick(context.Background())

	snap := enf.BuildHeartbeatSnapshot()
	// First tick (10s) + capped suspend tick (2 * 10s = 20s) = 30s, NOT 7210s!
	if snap.UsageSec["lisa"] != 30 {
		t.Fatalf("expected suspend delta capped at 20s (total 30s), got %d", snap.UsageSec["lisa"])
	}
}
