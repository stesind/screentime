package agent

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Session describes one systemd-logind user session.
type Session struct {
	ID         string
	UID        int
	Username   string
	Type       string // "wayland", "x11", "tty", "unspecified"
	State      string // "active", "online", "closing"
	Active     bool
	LockedHint bool
	IdleHint   bool
}

// IsGraphical returns true for desktop sessions (wayland or x11), or tty when countTTY is enabled.
func (s Session) IsGraphical(countTTY bool) bool {
	switch strings.ToLower(s.Type) {
	case "wayland", "x11":
		return true
	case "tty":
		return countTTY
	default:
		return false
	}
}

// IsCountingActive returns true when the session should count toward screen time per ADR 0004.
func (s Session) IsCountingActive(countTTY bool) bool {
	if !s.IsGraphical(countTTY) {
		return false
	}
	return strings.EqualFold(s.State, "active") && s.Active && !s.LockedHint && !s.IdleHint
}

// SessionManager abstracts systemd-logind interaction for easy unit testing.
type SessionManager interface {
	ListSessions(ctx context.Context) ([]Session, error)
	LockSession(ctx context.Context, sessionID string) error
	UnlockSession(ctx context.Context, sessionID string) error
	TerminateSession(ctx context.Context, sessionID string) error
}

// LoginctlManager interacts with systemd-logind via the loginctl CLI.
type LoginctlManager struct {
	Binary string
}

// NewLoginctlManager returns a SessionManager backed by loginctl.
func NewLoginctlManager() *LoginctlManager {
	return &LoginctlManager{Binary: "loginctl"}
}

func (m *LoginctlManager) ListSessions(ctx context.Context) ([]Session, error) {
	bin := m.Binary
	if bin == "" {
		bin = "loginctl"
	}
	out, err := exec.CommandContext(ctx, bin, "list-sessions", "--no-legend", "--no-pager").Output()
	if err != nil {
		return nil, fmt.Errorf("loginctl list-sessions: %w", err)
	}
	var sessions []Session
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		id := fields[0]
		uid, _ := strconv.Atoi(fields[1])
		username := fields[2]

		props, err := m.showSession(ctx, bin, id)
		if err != nil {
			continue
		}
		if props.Username == "" {
			props.Username = username
		}
		if props.UID == 0 {
			props.UID = uid
		}
		props.ID = id
		sessions = append(sessions, props)
	}
	return sessions, nil
}

func (m *LoginctlManager) showSession(ctx context.Context, bin, id string) (Session, error) {
	out, err := exec.CommandContext(
		ctx, bin, "show-session", id,
		"-p", "Type",
		"-p", "State",
		"-p", "Active",
		"-p", "LockedHint",
		"-p", "IdleHint",
		"-p", "User",
		"-p", "Name",
	).Output()
	if err != nil {
		return Session{}, err
	}
	return parseShowSessionOutput(string(out)), nil
}

func parseShowSessionOutput(raw string) Session {
	var s Session
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "Type":
			s.Type = v
		case "State":
			s.State = v
		case "Active":
			s.Active = strings.EqualFold(v, "yes")
		case "LockedHint":
			s.LockedHint = strings.EqualFold(v, "yes")
		case "IdleHint":
			s.IdleHint = strings.EqualFold(v, "yes")
		case "User":
			s.UID, _ = strconv.Atoi(v)
		case "Name":
			s.Username = v
		}
	}
	return s
}

func (m *LoginctlManager) LockSession(ctx context.Context, sessionID string) error {
	return m.run(ctx, "lock-session", sessionID)
}

func (m *LoginctlManager) UnlockSession(ctx context.Context, sessionID string) error {
	return m.run(ctx, "unlock-session", sessionID)
}

func (m *LoginctlManager) TerminateSession(ctx context.Context, sessionID string) error {
	return m.run(ctx, "terminate-session", sessionID)
}

func (m *LoginctlManager) run(ctx context.Context, action, sessionID string) error {
	bin := m.Binary
	if bin == "" {
		bin = "loginctl"
	}
	cmd := exec.CommandContext(ctx, bin, action, sessionID)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("loginctl %s %s: %w (%s)", action, sessionID, err, strings.TrimSpace(string(out)))
	}
	return nil
}
