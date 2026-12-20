package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

// LocalState manages atomic persistence in /var/lib/screentime and runtime markers in /run/screentime.
type LocalState struct {
	StateDir   string
	RuntimeDir string
}

// DailyUsageFile is persisted atomically as /var/lib/screentime/usage-YYYY-MM-DD.json.
type DailyUsageFile struct {
	Date     string         `json:"date"`
	UsageSec map[string]int `json:"usage_sec"`
}

// NewLocalState prepares required directories.
func NewLocalState(stateDir, runtimeDir string) (*LocalState, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir state dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(runtimeDir, "blocked"), 0o755); err != nil {
		return nil, fmt.Errorf("mkdir runtime blocked dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(runtimeDir, "status"), 0o755); err != nil {
		return nil, fmt.Errorf("mkdir runtime status dir: %w", err)
	}
	return &LocalState{
		StateDir:   stateDir,
		RuntimeDir: runtimeDir,
	}, nil
}

func (l *LocalState) policyPath() string {
	return filepath.Join(l.StateDir, "policy.json")
}

func (l *LocalState) usagePath(date string) string {
	return filepath.Join(l.StateDir, "usage-"+date+".json")
}

// LoadPolicy reads the cached PolicyResponse from disk. Returns (nil, nil) if not cached yet.
func (l *LocalState) LoadPolicy() (*protocol.PolicyResponse, error) {
	b, err := os.ReadFile(l.policyPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p protocol.PolicyResponse
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.Users == nil {
		p.Users = map[string]protocol.UserPolicy{}
	}
	return &p, nil
}

// SavePolicy writes PolicyResponse atomically to /var/lib/screentime/policy.json.
func (l *LocalState) SavePolicy(p protocol.PolicyResponse) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(l.policyPath(), b, 0o600)
}

// LoadUsage reads today's local usage counters. Returns an empty map if no file exists yet.
func (l *LocalState) LoadUsage(date string) (map[string]int, error) {
	b, err := os.ReadFile(l.usagePath(date))
	if os.IsNotExist(err) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, err
	}
	var uf DailyUsageFile
	if err := json.Unmarshal(b, &uf); err != nil {
		return map[string]int{}, err
	}
	if uf.UsageSec == nil {
		return map[string]int{}, nil
	}
	return uf.UsageSec, nil
}

// SaveUsage persists today's local usage counters atomically.
func (l *LocalState) SaveUsage(date string, usage map[string]int) error {
	b, err := json.MarshalIndent(DailyUsageFile{
		Date:     date,
		UsageSec: usage,
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(l.usagePath(date), b, 0o600)
}

// PruneOldUsage removes usage files older than keepDays.
func (l *LocalState) PruneOldUsage(now time.Time, keepDays int) {
	entries, err := os.ReadDir(l.StateDir)
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -keepDays)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "usage-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		dateStr := strings.TrimSuffix(strings.TrimPrefix(name, "usage-"), ".json")
		d, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			continue
		}
		if d.Before(cutoff) {
			_ = os.Remove(filepath.Join(l.StateDir, name))
		}
	}
}

// SetBlocked creates or removes /run/screentime/blocked/<uid> for PAM login blocking.
func (l *LocalState) SetBlocked(uid int, blocked bool, reason string) error {
	p := filepath.Join(l.RuntimeDir, "blocked", strconv.Itoa(uid))
	if !blocked {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return writeFileAtomic(p, []byte(reason+"\n"), 0o644)
}

// WriteUserStatus writes /run/screentime/status/<uid>.json atomically for the desktop notifier.
func (l *LocalState) WriteUserStatus(st protocol.UserStatusFile) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	p := filepath.Join(l.RuntimeDir, "status", strconv.Itoa(st.UID)+".json")
	return writeFileAtomic(p, b, 0o644)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
