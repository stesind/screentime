package policy

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

// WeekdayKeys lists the canonical lowercase 3-letter weekday keys Monday..Sunday.
var WeekdayKeys = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// WeekdayLabelsDE maps canonical weekday keys to German labels.
var WeekdayLabelsDE = map[string]string{
	"mon": "Montag",
	"tue": "Dienstag",
	"wed": "Mittwoch",
	"thu": "Donnerstag",
	"fri": "Freitag",
	"sat": "Samstag",
	"sun": "Sonntag",
}

// BlockReason identifies why a user is currently disallowed.
type BlockReason string

const (
	ReasonNone          BlockReason = ""
	ReasonManualLock    BlockReason = "manual_lock"
	ReasonDayBlocked    BlockReason = "day_blocked"
	ReasonOutsideWindow BlockReason = "outside_window"
	ReasonDailyLimit    BlockReason = "daily_limit"
)

// Decision is the result of evaluating a UserPolicy at a given point in time.
type Decision struct {
	Allowed            bool
	Reason             BlockReason
	RemainingSec       int // -1 means unlimited
	DailyLimitSec      int // -1 means unlimited
	DailyTotalUsedSec  int
	EffectiveBonusMin  int
	WindowRemainingSec int // -1 means no window restriction
	NextWindowStart    string
}

// WeekdayKey converts time.Weekday to the protocol key ("mon".."sun").
func WeekdayKey(w time.Weekday) string {
	switch w {
	case time.Monday:
		return "mon"
	case time.Tuesday:
		return "tue"
	case time.Wednesday:
		return "wed"
	case time.Thursday:
		return "thu"
	case time.Friday:
		return "fri"
	case time.Saturday:
		return "sat"
	case time.Sunday:
		return "sun"
	default:
		return "mon"
	}
}

// ParseClockMinutes parses "HH:MM" into minutes since 00:00 (0..1440, allowing "24:00").
func ParseClockMinutes(s string) (int, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid time %q: expected HH:MM", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, fmt.Errorf("invalid hour in %q: %w", s, err)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, fmt.Errorf("invalid minute in %q: %w", s, err)
	}
	if h == 24 && m == 0 {
		return 24 * 60, nil
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("time %q out of range", s)
	}
	return h*60 + m, nil
}

// ValidateWindows validates a map of weekday -> [start, end] pairs.
func ValidateWindows(windows map[string][][2]string) error {
	for day, spans := range windows {
		if !isValidWeekday(day) {
			return fmt.Errorf("unknown weekday %q", day)
		}
		for _, span := range spans {
			startMin, err := ParseClockMinutes(span[0])
			if err != nil {
				return fmt.Errorf("%s: %w", day, err)
			}
			endMin, err := ParseClockMinutes(span[1])
			if err != nil {
				return fmt.Errorf("%s: %w", day, err)
			}
			if endMin <= startMin {
				return fmt.Errorf("%s: window end %q must be after start %q", day, span[1], span[0])
			}
		}
	}
	return nil
}

// ValidateDailyLimits validates a map of weekday -> daily limit in minutes.
func ValidateDailyLimits(limits map[string]int) error {
	for day, mins := range limits {
		if !isValidWeekday(day) {
			return fmt.Errorf("unknown weekday %q", day)
		}
		if mins < 0 || mins > 24*60 {
			return fmt.Errorf("%s: daily limit %d must be between 0 and 1440", day, mins)
		}
	}
	return nil
}

func isValidWeekday(day string) bool {
	for _, k := range WeekdayKeys {
		if k == day {
			return true
		}
	}
	return false
}

// Evaluate determines whether a user is currently allowed to use the computer
// and how many seconds remain.
//
// policyDate is the YYYY-MM-DD date from PolicyResponse (used to expire stale
// bonus_min_today and used_elsewhere_sec automatically on day rollover).
// localUsedSec is the local usage recorded on this machine for now's date.
func Evaluate(up protocol.UserPolicy, policyDate string, localUsedSec int, now time.Time) Decision {
	if localUsedSec < 0 {
		localUsedSec = 0
	}

	nowDate := now.Format("2006-01-02")
	sameDay := policyDate == "" || policyDate == nowDate

	effectiveBonus := 0
	elsewhereSec := 0
	if sameDay {
		effectiveBonus = up.BonusMinToday
		if up.UsedElsewhereSec > 0 {
			elsewhereSec = up.UsedElsewhereSec
		}
	}

	totalUsedSec := localUsedSec + elsewhereSec
	dayKey := WeekdayKey(now.Weekday())

	dec := Decision{
		Allowed:            true,
		Reason:             ReasonNone,
		RemainingSec:       -1,
		DailyLimitSec:      -1,
		DailyTotalUsedSec:  totalUsedSec,
		EffectiveBonusMin:  effectiveBonus,
		WindowRemainingSec: -1,
	}

	// 1. Daily limit calculation (computed first so UI/status always sees quota numbers).
	hasDailyLimit := false
	dailyRemaining := -1
	if up.DailyLimitsMin != nil {
		if baseMin, ok := up.DailyLimitsMin[dayKey]; ok {
			hasDailyLimit = true
			effectiveMin := baseMin + effectiveBonus
			if effectiveMin < 0 {
				effectiveMin = 0
			}
			dec.DailyLimitSec = effectiveMin * 60
			dailyRemaining = dec.DailyLimitSec - totalUsedSec
			if dailyRemaining < 0 {
				dailyRemaining = 0
			}
		}
	}

	// 2. Allowed time windows calculation.
	windowBlocked := false
	windowDayBlocked := false
	if up.Windows != nil {
		if spans, ok := up.Windows[dayKey]; ok {
			if len(spans) == 0 {
				windowDayBlocked = true
			} else {
				inWindow, winRem, nextStart := evalWindows(spans, now)
				dec.NextWindowStart = nextStart
				if inWindow {
					dec.WindowRemainingSec = winRem
				} else {
					windowBlocked = true
					dec.WindowRemainingSec = 0
				}
			}
		}
	}

	// 3. Determine overall RemainingSec when allowed.
	if hasDailyLimit && dec.WindowRemainingSec >= 0 {
		dec.RemainingSec = min(dailyRemaining, dec.WindowRemainingSec)
	} else if hasDailyLimit {
		dec.RemainingSec = dailyRemaining
	} else if dec.WindowRemainingSec >= 0 {
		dec.RemainingSec = dec.WindowRemainingSec
	}

	// 4. Priority of block reasons:
	//    manual_lock > day_blocked > outside_window > daily_limit
	if up.LockedUntil != nil && now.Before(*up.LockedUntil) {
		dec.Allowed = false
		dec.Reason = ReasonManualLock
		dec.RemainingSec = 0
		return dec
	}

	if windowDayBlocked || (hasDailyLimit && dec.DailyLimitSec == 0) {
		dec.Allowed = false
		dec.Reason = ReasonDayBlocked
		dec.RemainingSec = 0
		return dec
	}

	if windowBlocked {
		dec.Allowed = false
		dec.Reason = ReasonOutsideWindow
		dec.RemainingSec = 0
		return dec
	}

	if hasDailyLimit && dailyRemaining <= 0 {
		dec.Allowed = false
		dec.Reason = ReasonDailyLimit
		dec.RemainingSec = 0
		return dec
	}

	return dec
}

type parsedSpan struct {
	startSec int
	endSec   int
	startStr string
}

func evalWindows(spans [][2]string, now time.Time) (inWindow bool, remainingSec int, nextStart string) {
	nowSec := now.Hour()*3600 + now.Minute()*60 + now.Second()
	parsed := make([]parsedSpan, 0, len(spans))
	for _, s := range spans {
		sm, err1 := ParseClockMinutes(s[0])
		em, err2 := ParseClockMinutes(s[1])
		if err1 != nil || err2 != nil || em <= sm {
			continue
		}
		parsed = append(parsed, parsedSpan{
			startSec: sm * 60,
			endSec:   em * 60,
			startStr: strings.TrimSpace(s[0]),
		})
	}
	if len(parsed) == 0 {
		return false, 0, ""
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].startSec == parsed[j].startSec {
			return parsed[i].endSec < parsed[j].endSec
		}
		return parsed[i].startSec < parsed[j].startSec
	})

	// Merge overlapping/adjacent spans so back-to-back windows seamlessly extend remaining time.
	merged := []parsedSpan{parsed[0]}
	for _, sp := range parsed[1:] {
		last := &merged[len(merged)-1]
		if sp.startSec <= last.endSec {
			if sp.endSec > last.endSec {
				last.endSec = sp.endSec
			}
		} else {
			merged = append(merged, sp)
		}
	}

	for _, sp := range merged {
		if nowSec >= sp.startSec && nowSec < sp.endSec {
			return true, sp.endSec - nowSec, ""
		}
		if sp.startSec > nowSec && nextStart == "" {
			nextStart = sp.startStr
		}
	}
	return false, 0, nextStart
}

// ParseWindowsInput parses a human-friendly comma-separated window string such as
// "09:00-12:00, 15:00-19:30" into [][2]string.
// Special values:
//   - "" -> returns (nil, false, nil) meaning "no window restriction for this day"
//   - "-" or "gesperrt" or "none" -> returns ([][2]string{}, true, nil) meaning "day blocked"
func ParseWindowsInput(raw string) ([][2]string, bool, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false, nil
	}
	lower := strings.ToLower(s)
	if lower == "-" || lower == "gesperrt" || lower == "none" {
		return [][2]string{}, true, nil
	}

	parts := strings.Split(s, ",")
	out := make([][2]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		bounds := strings.Split(p, "-")
		if len(bounds) != 2 {
			return nil, false, fmt.Errorf("ungültiges Zeitfenster %q (Format: HH:MM-HH:MM)", p)
		}
		startStr := strings.TrimSpace(bounds[0])
		endStr := strings.TrimSpace(bounds[1])
		sm, err := ParseClockMinutes(startStr)
		if err != nil {
			return nil, false, fmt.Errorf("ungültige Startzeit in %q", p)
		}
		em, err := ParseClockMinutes(endStr)
		if err != nil {
			return nil, false, fmt.Errorf("ungültige Endzeit in %q", p)
		}
		if em <= sm {
			return nil, false, fmt.Errorf("Endzeit muss nach Startzeit liegen (%q)", p)
		}
		out = append(out, [2]string{formatMinutes(sm), formatMinutes(em)})
	}
	if len(out) == 0 {
		return nil, false, nil
	}
	return out, true, nil
}

// FormatWindowsInput formats [][2]string back to the form input representation.
func FormatWindowsInput(spans [][2]string, present bool) string {
	if !present {
		return ""
	}
	if len(spans) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(spans))
	for _, sp := range spans {
		parts = append(parts, sp[0]+"-"+sp[1])
	}
	return strings.Join(parts, ", ")
}

func formatMinutes(total int) string {
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}
