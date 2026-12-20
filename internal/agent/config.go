package agent

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config represents /etc/screentime/agent.toml.
type Config struct {
	ServerURL        string   `toml:"server_url"`
	TokenFile        string   `toml:"token_file"`
	StateDir         string   `toml:"state_dir"`
	RuntimeDir       string   `toml:"runtime_dir"`
	ManagedUsers     []string `toml:"managed_users"`
	TickSeconds      int      `toml:"tick_seconds"`
	HeartbeatSeconds int      `toml:"heartbeat_seconds"`
	CountTTY         bool     `toml:"count_tty"`
}

// LoadConfig loads and validates the agent TOML configuration.
func LoadConfig(path string) (Config, error) {
	cfg := Config{
		TokenFile:        "/etc/screentime/token",
		StateDir:         "/var/lib/screentime",
		RuntimeDir:       "/run/screentime",
		TickSeconds:      10,
		HeartbeatSeconds: 30,
		CountTTY:         false,
	}
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if cfg.ServerURL == "" {
		return Config{}, errors.New("server_url darf nicht leer sein")
	}
	if cfg.TickSeconds < 2 || cfg.TickSeconds > 60 {
		cfg.TickSeconds = 10
	}
	if cfg.HeartbeatSeconds < 10 || cfg.HeartbeatSeconds > 300 {
		cfg.HeartbeatSeconds = 30
	}

	// Normalize and deduplicate managed_users.
	seen := map[string]bool{}
	clean := make([]string, 0, len(cfg.ManagedUsers))
	for _, u := range cfg.ManagedUsers {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		clean = append(clean, u)
	}
	cfg.ManagedUsers = clean
	return cfg, nil
}

// TickInterval returns the local enforcement tick duration.
func (c Config) TickInterval() time.Duration {
	return time.Duration(c.TickSeconds) * time.Second
}

// HeartbeatInterval returns the server heartbeat sync duration.
func (c Config) HeartbeatInterval() time.Duration {
	return time.Duration(c.HeartbeatSeconds) * time.Second
}

// LoadToken reads the Bearer token from TokenFile and logs a warning if permissions are overly broad.
func LoadToken(tokenFile string, logger *log.Logger) (string, error) {
	info, err := os.Stat(tokenFile)
	if err != nil {
		return "", fmt.Errorf("stat token file %s: %w", tokenFile, err)
	}
	if info.Mode().Perm()&0o077 != 0 && logger != nil {
		logger.Printf("WARNUNG: Token-Datei %s hat zu offene Rechte (%04o), empfohlen ist 0600!", tokenFile, info.Mode().Perm())
	}
	b, err := os.ReadFile(tokenFile)
	if err != nil {
		return "", fmt.Errorf("read token file %s: %w", tokenFile, err)
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", fmt.Errorf("token file %s is empty", tokenFile)
	}
	return tok, nil
}
