package policy

import (
	"testing"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestEvaluateDailyLimitAndBonus(t *testing.T) {
	// 2026-12-21 is a Monday.
	now := mustTime("2026-12-21T16:00:00+01:00")
	up := protocol.UserPolicy{
		ProfileID:        "lisa",
		DailyLimitsMin:   map[string]int{"mon": 60},
		Windows:          map[string][][2]string{"mon": {{"15:00", "19:30"}}},
		BonusMinToday:    30,
		UsedElsewhereSec: 600, // 10 min
	}

	// Local 50 min + elsewhere 10 min = 60 min used; limit 60 + 30 = 90 min -> 30 min left.
	dec := Evaluate(up, "2026-12-21", 3000, now)
	if !dec.Allowed {
		t.Fatalf("expected allowed, got blocked (%s)", dec.Reason)
	}
	if dec.RemainingSec != 1800 {
		t.Fatalf("expected 1800s remaining, got %d", dec.RemainingSec)
	}
	if dec.DailyLimitSec != 5400 {
		t.Fatalf("expected DailyLimitSec 5400, got %d", dec.DailyLimitSec)
	}

	// Local 80 min + elsewhere 10 min = 90 min -> limit reached.
	dec = Evaluate(up, "2026-12-21", 4800, now)
	if dec.Allowed || dec.Reason != ReasonDailyLimit {
		t.Fatalf("expected daily_limit block, got allowed=%v reason=%s", dec.Allowed, dec.Reason)
	}
}

func TestEvaluateDayRolloverExpiresBonusAndElsewhere(t *testing.T) {
	// Policy was fetched on Sunday 2026-12-20 with +60m bonus and 3600s used elsewhere.
	// Now it is Monday 2026-12-21 (offline rollover).
	now := mustTime("2026-12-21T16:00:00+01:00")
	up := protocol.UserPolicy{
		ProfileID:        "lisa",
		DailyLimitsMin:   map[string]int{"mon": 60, "sun": 120},
		BonusMinToday:    60,
		UsedElsewhereSec: 3600,
	}

	dec := Evaluate(up, "2026-12-20", 0, now)
	if !dec.Allowed {
		t.Fatalf("expected allowed after rollover, got %s", dec.Reason)
	}
	if dec.EffectiveBonusMin != 0 {
		t.Fatalf("expected stale bonus to expire, got %d", dec.EffectiveBonusMin)
	}
	if dec.DailyTotalUsedSec != 0 {
		t.Fatalf("expected stale used_elsewhere to expire, got %d", dec.DailyTotalUsedSec)
	}
	if dec.RemainingSec != 3600 {
		t.Fatalf("expected full 3600s for Monday, got %d", dec.RemainingSec)
	}
}

func TestEvaluateWindowsAndRemainingClamp(t *testing.T) {
	// Monday 19:20 -> only 10 min left in window, even though daily limit has 50 min left.
	now := mustTime("2026-12-21T19:20:00+01:00")
	up := protocol.UserPolicy{
		ProfileID:      "lisa",
		DailyLimitsMin: map[string]int{"mon": 60},
		Windows:        map[string][][2]string{"mon": {{"15:00", "19:30"}}},
	}

	dec := Evaluate(up, "2026-12-21", 600, now)
	if !dec.Allowed {
		t.Fatalf("expected allowed, got %s", dec.Reason)
	}
	if dec.RemainingSec != 600 {
		t.Fatalf("expected remaining clamped to window end (600s), got %d", dec.RemainingSec)
	}

	// Outside window before start -> reports NextWindowStart.
	early := mustTime("2026-12-21T14:00:00+01:00")
	dec = Evaluate(up, "2026-12-21", 0, early)
	if dec.Allowed || dec.Reason != ReasonOutsideWindow {
		t.Fatalf("expected outside_window, got allowed=%v reason=%s", dec.Allowed, dec.Reason)
	}
	if dec.NextWindowStart != "15:00" {
		t.Fatalf("expected next window 15:00, got %q", dec.NextWindowStart)
	}
}

func TestEvaluateEmptyWindowAndZeroLimitBlockDay(t *testing.T) {
	now := mustTime("2026-12-21T16:00:00+01:00")

	// Empty window slice blocks day.
	up1 := protocol.UserPolicy{
		Windows: map[string][][2]string{"mon": {}},
	}
	dec := Evaluate(up1, "2026-12-21", 0, now)
	if dec.Allowed || dec.Reason != ReasonDayBlocked {
		t.Fatalf("expected day_blocked for empty windows, got allowed=%v reason=%s", dec.Allowed, dec.Reason)
	}

	// Limit 0 blocks day unless positive bonus is granted.
	up2 := protocol.UserPolicy{
		DailyLimitsMin: map[string]int{"mon": 0},
	}
	dec = Evaluate(up2, "2026-12-21", 0, now)
	if dec.Allowed || dec.Reason != ReasonDayBlocked {
		t.Fatalf("expected day_blocked for 0 min limit, got allowed=%v reason=%s", dec.Allowed, dec.Reason)
	}

	// Positive bonus unlocks a 0-min day.
	up2.BonusMinToday = 15
	dec = Evaluate(up2, "2026-12-21", 0, now)
	if !dec.Allowed || dec.RemainingSec != 900 {
		t.Fatalf("expected bonus to unlock 0-min day with 900s, got allowed=%v rem=%d", dec.Allowed, dec.RemainingSec)
	}
}

func TestEvaluateManualLockTakesPriority(t *testing.T) {
	now := mustTime("2026-12-21T16:00:00+01:00")
	until := now.Add(2 * time.Hour)
	up := protocol.UserPolicy{
		DailyLimitsMin: map[string]int{"mon": 120},
		LockedUntil:    &until,
	}
	dec := Evaluate(up, "2026-12-21", 0, now)
	if dec.Allowed || dec.Reason != ReasonManualLock {
		t.Fatalf("expected manual_lock, got allowed=%v reason=%s", dec.Allowed, dec.Reason)
	}

	// After lock expires -> allowed again.
	dec = Evaluate(up, "2026-12-21", 0, until.Add(time.Second))
	if !dec.Allowed {
		t.Fatalf("expected allowed after lock expiry, got %s", dec.Reason)
	}
}

func TestEvaluateUnlimitedDay(t *testing.T) {
	now := mustTime("2026-12-21T16:00:00+01:00")
	up := protocol.UserPolicy{
		DailyLimitsMin: map[string]int{"tue": 60}, // mon missing -> unlimited
		Windows:        map[string][][2]string{},  // mon missing -> no window
	}
	dec := Evaluate(up, "2026-12-21", 10000, now)
	if !dec.Allowed || dec.RemainingSec != -1 || dec.DailyLimitSec != -1 {
		t.Fatalf("expected unlimited allowed, got %+v", dec)
	}
}

func TestParseAndFormatWindowsInput(t *testing.T) {
	spans, present, err := ParseWindowsInput("9:00-12:00, 15:00-19:30")
	if err != nil || !present || len(spans) != 2 {
		t.Fatalf("unexpected parse result: spans=%v present=%v err=%v", spans, present, err)
	}
	if got := FormatWindowsInput(spans, present); got != "09:00-12:00, 15:00-19:30" {
		t.Fatalf("unexpected formatted windows: %q", got)
	}

	spans, present, err = ParseWindowsInput("-")
	if err != nil || !present || len(spans) != 0 {
		t.Fatalf("expected blocked empty slice for '-', got spans=%v present=%v err=%v", spans, present, err)
	}
	if got := FormatWindowsInput(spans, present); got != "-" {
		t.Fatalf("expected '-', got %q", got)
	}

	_, present, err = ParseWindowsInput("")
	if err != nil || present {
		t.Fatalf("expected absent for empty string, got present=%v err=%v", present, err)
	}
}
