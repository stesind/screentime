package protocol

import "time"

// PolicyResponse is returned by GET /api/v1/client/policy and cached on the client.
type PolicyResponse struct {
	Version    int64                 `json:"version"`
	ServerTime time.Time             `json:"server_time"`
	Timezone   string                `json:"timezone"`
	Date       string                `json:"date"`
	Users      map[string]UserPolicy `json:"users"`
}

// UserPolicy describes the rules and daily state for one managed Linux user on a client.
type UserPolicy struct {
	ProfileID        string                 `json:"profile_id"`
	DisplayName      string                 `json:"display_name,omitempty"`
	DailyLimitsMin   map[string]int         `json:"daily_limits_min"`
	Windows          map[string][][2]string `json:"windows"`
	BonusMinToday    int                    `json:"bonus_min_today"`
	UsedElsewhereSec int                    `json:"used_elsewhere_sec"`
	LockedUntil      *time.Time             `json:"locked_until"`
	GraceMinutes     int                    `json:"grace_minutes"`
}

// HeartbeatRequest is sent periodically by the client to POST /api/v1/client/heartbeat.
type HeartbeatRequest struct {
	Date        string         `json:"date"`
	UsageSec    map[string]int `json:"usage_sec"`
	ActiveUsers []string       `json:"active_users"`
	LockedUsers []string       `json:"locked_users"`
}

// HeartbeatResponse is returned by POST /api/v1/client/heartbeat.
type HeartbeatResponse struct {
	PolicyVersion    int64          `json:"policy_version"`
	ServerTime       time.Time      `json:"server_time"`
	Date             string         `json:"date"`
	UsedElsewhereSec map[string]int `json:"used_elsewhere_sec"`
}

// PolicyChangedEvent is sent over SSE as "event: policy_changed".
type PolicyChangedEvent struct {
	Version int64 `json:"version"`
}

// UserStatusFile is written by screentime-agent to /run/screentime/status/<uid>.json
// so an unprivileged user-session notifier can show desktop warnings.
type UserStatusFile struct {
	Username          string    `json:"username"`
	UID               int       `json:"uid"`
	Date              string    `json:"date"`
	Allowed           bool      `json:"allowed"`
	Reason            string    `json:"reason,omitempty"`
	RemainingSec      int       `json:"remaining_sec"`
	DailyLimitSec     int       `json:"daily_limit_sec"`
	DailyUsedSec      int       `json:"daily_used_sec"`
	BonusMinToday     int       `json:"bonus_min_today"`
	GraceRemainingSec int       `json:"grace_remaining_sec,omitempty"`
	NextWindowStart   string    `json:"next_window_start,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}
