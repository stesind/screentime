package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/stesind/screentime/internal/policy"
	"github.com/stesind/screentime/internal/protocol"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")
	ErrEmailExists   = errors.New("email already exists")
	ErrLastAdmin     = errors.New("last admin")
	slugUnsafeRe     = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// Admin represents an authenticated parent account.
type Admin struct {
	ID           int64
	Username     string
	Email        string
	PasswordHash string
	Pending      bool
	CreatedAt    time.Time
}

// AdminTOTP represents the TOTP (authenticator app) configuration of an admin.
type AdminTOTP struct {
	AdminID   int64
	Secret    string
	Enabled   bool
	CreatedAt time.Time
}

// WebSession represents an active server-side web UI session.
type WebSession struct {
	TokenHash string
	AdminID   int64
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

// Profile represents a child profile managed across one or more Linux PCs.
type Profile struct {
	ID             string
	Name           string
	DailyLimitsMin map[string]int
	Windows        map[string][][2]string
	GraceMinutes   int
	LockedUntil    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Client represents a managed Linux computer authenticating via Bearer token.
type Client struct {
	ID        string
	Name      string
	TokenHash string
	LastSeen  *time.Time
	CreatedAt time.Time
	Mappings  []ClientMapping
}

// ClientMapping links a Linux username on a Client PC to a child Profile.
type ClientMapping struct {
	ClientID      string
	ClientName    string
	LinuxUsername string
	ProfileID     string
	ProfileName   string
}

// APIToken represents a scoped admin API token (e.g. for Home Assistant).
type APIToken struct {
	ID        string
	Name      string
	TokenHash string
	LastSeen  *time.Time
	CreatedAt time.Time
}

// ProfileDashboardState aggregates live usage and rule status for the Web UI dashboard.
type ProfileDashboardState struct {
	Profile       Profile
	BonusMinToday int
	TotalUsedSec  int
	Decision      policy.Decision
	ActiveClients []string
	OnlineClients []string
	MappedClients []ClientMapping
}

// ClientDayUsage holds one computer's usage on a specific date for one child profile.
type ClientDayUsage struct {
	ClientID   string
	ClientName string
	UsedSec    int
}

// DayUsageSummary aggregates all computers' usage for one profile on one date.
type DayUsageSummary struct {
	Date     string
	Time     time.Time
	TotalSec int
	Clients  []ClientDayUsage
}

// Store wraps SQLite persistence for screentime-server.
type Store struct {
	db *sql.DB
}

// OpenStore opens (or creates) the SQLite database in dbPath with safe pragmas and 0600 permissions.
func OpenStore(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
		if _, err := os.Stat(dbPath); os.IsNotExist(err) {
			f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				return nil, fmt.Errorf("create db file: %w", err)
			}
			_ = f.Close()
		}
		_ = os.Chmod(dbPath, 0o600)
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)", dbPath)
	} else {
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(ON)"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite works best with a single writer pool connection in WAL mode.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping verifies database connectivity for /healthz.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

INSERT OR IGNORE INTO meta (key, value) VALUES ('policy_version', '1');

CREATE TABLE IF NOT EXISTS admins (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	email TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS web_sessions (
	token_hash TEXT PRIMARY KEY,
	admin_id INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
	csrf_token TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS profiles (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	daily_limits_json TEXT NOT NULL,
	windows_json TEXT NOT NULL,
	grace_minutes INTEGER NOT NULL DEFAULT 2,
	locked_until TEXT,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS daily_bonuses (
	profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	date TEXT NOT NULL,
	bonus_min INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (profile_id, date)
);

CREATE TABLE IF NOT EXISTS clients (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	last_seen TEXT,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS client_users (
	client_id TEXT NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
	linux_username TEXT NOT NULL,
	profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	PRIMARY KEY (client_id, linux_username)
);

CREATE TABLE IF NOT EXISTS client_usage (
	client_id TEXT NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
	profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	date TEXT NOT NULL,
	used_sec INTEGER NOT NULL DEFAULT 0,
	active INTEGER NOT NULL DEFAULT 0,
	locked INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (client_id, profile_id, date)
);

CREATE TABLE IF NOT EXISTS api_tokens (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	last_seen TEXT,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_totp (
	admin_id INTEGER PRIMARY KEY REFERENCES admins(id) ON DELETE CASCADE,
	secret TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_recovery_codes (
	admin_id INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
	code_hash TEXT NOT NULL,
	used INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	PRIMARY KEY (admin_id, code_hash)
);

CREATE TABLE IF NOT EXISTS web_2fa_challenges (
	token_hash TEXT PRIMARY KEY,
	admin_id INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_invites (
	token_hash TEXT PRIMARY KEY,
	admin_id INTEGER NOT NULL UNIQUE REFERENCES admins(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_password_resets (
	token_hash TEXT PRIMARY KEY,
	admin_id INTEGER NOT NULL UNIQUE REFERENCES admins(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	if err := s.ensureAdminEmailColumn(); err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_admins_email_unique ON admins(email) WHERE email <> ''`); err != nil {
		return fmt.Errorf("migrate admin email index: %w", err)
	}
	return nil
}

// ensureAdminEmailColumn adds the email column to databases created before
// email invitations/password resets were introduced.
func (s *Store) ensureAdminEmailColumn() error {
	rows, err := s.db.Query(`PRAGMA table_info(admins)`)
	if err != nil {
		return fmt.Errorf("inspect admins schema: %w", err)
	}
	defer rows.Close()

	hasEmail := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return fmt.Errorf("inspect admins schema: %w", err)
		}
		if name == "email" {
			hasEmail = true
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("inspect admins schema: %w", err)
	}
	if hasEmail {
		return nil
	}
	if _, err := s.db.Exec(`ALTER TABLE admins ADD COLUMN email TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add admins.email column: %w", err)
	}
	return nil
}

func (s *Store) bumpPolicyVersionTx(tx *sql.Tx) (int64, error) {
	var cur int64
	err := tx.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'policy_version'`).Scan(&cur)
	if err != nil {
		cur = 1
	}
	next := cur + 1
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES ('policy_version', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprintf("%d", next)); err != nil {
		return 0, err
	}
	return next, nil
}

// PolicyVersion returns the current global monotonic policy version.
func (s *Store) PolicyVersion() (int64, error) {
	var v int64
	err := s.db.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'policy_version'`).Scan(&v)
	if err != nil {
		return 1, err
	}
	return v, nil
}

// --- Admins & Sessions ---

func (s *Store) AdminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&n)
	return n, err
}

func (s *Store) CreateAdmin(username, passwordHash string) error {
	return s.CreateAdminWithEmail(username, "", passwordHash)
}

// CreateAdminWithEmail creates a parent account with an optional email address.
func (s *Store) CreateAdminWithEmail(username, email, passwordHash string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("Benutzername darf nicht leer sein")
	}
	normalizedEmail, err := NormalizeOptionalEmail(email)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT INTO admins (username, password_hash, email, created_at) VALUES (?, ?, ?, ?)`,
		username, passwordHash, normalizedEmail, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			if strings.Contains(strings.ToLower(err.Error()), "email") {
				return ErrEmailExists
			}
			return ErrAlreadyExists
		}
		return err
	}
	return nil
}

func (s *Store) GetAdminByUsername(username string) (*Admin, error) {
	var a Admin
	var created string
	err := s.db.QueryRow(
		`SELECT id, username, email, password_hash, created_at FROM admins WHERE username = ?`,
		strings.TrimSpace(username),
	).Scan(&a.ID, &a.Username, &a.Email, &a.PasswordHash, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.Pending = a.PasswordHash == ""
	a.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return &a, nil
}

func (s *Store) GetAdminByID(id int64) (*Admin, error) {
	var a Admin
	var created string
	err := s.db.QueryRow(
		`SELECT id, username, email, password_hash, created_at FROM admins WHERE id = ?`, id,
	).Scan(&a.ID, &a.Username, &a.Email, &a.PasswordHash, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.Pending = a.PasswordHash == ""
	a.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return &a, nil
}

// GetAdminByEmail looks up a parent account by its normalized email address.
func (s *Store) GetAdminByEmail(email string) (*Admin, error) {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		return nil, ErrNotFound
	}
	var a Admin
	var created string
	err = s.db.QueryRow(
		`SELECT id, username, email, password_hash, created_at FROM admins WHERE email = ?`, normalized,
	).Scan(&a.ID, &a.Username, &a.Email, &a.PasswordHash, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.Pending = a.PasswordHash == ""
	a.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return &a, nil
}

// ListAdmins returns all parent/admin accounts sorted by creation order.
func (s *Store) ListAdmins() ([]Admin, error) {
	rows, err := s.db.Query(`SELECT id, username, email, password_hash = '', created_at FROM admins ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var admins []Admin
	for rows.Next() {
		var a Admin
		var pending int
		var created string
		if err := rows.Scan(&a.ID, &a.Username, &a.Email, &pending, &created); err != nil {
			return nil, err
		}
		a.Pending = pending != 0
		a.CreatedAt, _ = time.Parse(time.RFC3339, created)
		admins = append(admins, a)
	}
	return admins, rows.Err()
}

// DeleteAdmin removes a parent/admin account and its sessions. The last remaining
// admin account cannot be deleted.
func (s *Store) DeleteAdmin(adminID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM admins WHERE id = ?`, adminID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}

	var total int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&total); err != nil {
		return err
	}
	if total <= 1 {
		return ErrLastAdmin
	}

	if _, err := tx.Exec(`DELETE FROM web_sessions WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM admins WHERE id = ?`, adminID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateAdminPassword(adminID int64, newHash, keepSessionHash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`UPDATE admins SET password_hash = ? WHERE id = ?`, newHash, adminID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if keepSessionHash != "" {
		if _, err := tx.Exec(`DELETE FROM web_sessions WHERE admin_id = ? AND token_hash != ?`, adminID, keepSessionHash); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`DELETE FROM web_sessions WHERE admin_id = ?`, adminID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM admin_invites WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM admin_password_resets WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateAdminEmail stores a normalized email address for an account.
func (s *Store) UpdateAdminEmail(adminID int64, email string) error {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE admins SET email = ? WHERE id = ?`, normalized, adminID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrEmailExists
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM admin_password_resets WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	return tx.Commit()
}

// --- TOTP / 2FA ---

func (s *Store) GetAdminTOTP(adminID int64) (*AdminTOTP, error) {
	var t AdminTOTP
	var enabled int
	var created string
	err := s.db.QueryRow(
		`SELECT admin_id, secret, enabled, created_at FROM admin_totp WHERE admin_id = ?`, adminID,
	).Scan(&t.AdminID, &t.Secret, &enabled, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled != 0
	t.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return &t, nil
}

func (s *Store) SaveAdminTOTPSecret(adminID int64, secret string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		INSERT INTO admin_totp (admin_id, secret, enabled, created_at)
		VALUES (?, ?, 0, ?)
		ON CONFLICT(admin_id) DO UPDATE SET secret = excluded.secret, enabled = 0, created_at = excluded.created_at`,
		adminID, secret, now)
	return err
}

func (s *Store) EnableAdminTOTP(adminID int64) error {
	res, err := s.db.Exec(`UPDATE admin_totp SET enabled = 1 WHERE admin_id = ?`, adminID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DisableAdminTOTP(adminID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM admin_recovery_codes WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM admin_totp WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM web_2fa_challenges WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReplaceAdminRecoveryCodes(adminID int64, codeHashes []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM admin_recovery_codes WHERE admin_id = ?`, adminID); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, h := range codeHashes {
		if _, err := tx.Exec(
			`INSERT INTO admin_recovery_codes (admin_id, code_hash, used, created_at) VALUES (?, ?, 0, ?)`,
			adminID, h, now,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ConsumeAdminRecoveryCode(adminID int64, codeHash string) (bool, error) {
	res, err := s.db.Exec(
		`UPDATE admin_recovery_codes SET used = 1 WHERE admin_id = ? AND code_hash = ? AND used = 0`,
		adminID, codeHash,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) CreateLoginChallenge(adminID int64) (string, time.Time, error) {
	raw, err := GenerateToken()
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	exp := now.Add(twoFactorChallengeTTL)
	_, err = s.db.Exec(
		`INSERT INTO web_2fa_challenges (token_hash, admin_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		HashToken(raw), adminID, exp.Format(time.RFC3339), now.Format(time.RFC3339),
	)
	if err != nil {
		return "", time.Time{}, err
	}
	return raw, exp, nil
}

func (s *Store) GetLoginChallenge(raw string) (*Admin, error) {
	if raw == "" {
		return nil, ErrNotFound
	}
	var adminID int64
	var expStr string
	err := s.db.QueryRow(
		`SELECT admin_id, expires_at FROM web_2fa_challenges WHERE token_hash = ?`, HashToken(raw),
	).Scan(&adminID, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || time.Now().UTC().After(exp) {
		_, _ = s.db.Exec(`DELETE FROM web_2fa_challenges WHERE token_hash = ?`, HashToken(raw))
		return nil, ErrNotFound
	}
	return s.GetAdminByID(adminID)
}

func (s *Store) DeleteLoginChallenge(raw string) error {
	if raw == "" {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM web_2fa_challenges WHERE token_hash = ?`, HashToken(raw))
	return err
}

// CreateAdminInvite creates a pending parent account (no usable password yet)
// and a single-use invitation token.
func (s *Store) CreateAdminInvite(username, email string, now time.Time) (*Admin, string, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, "", errors.New("Benutzername darf nicht leer sein")
	}
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return nil, "", err
	}
	raw, err := GenerateToken()
	if err != nil {
		return nil, "", err
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	ts := now.Format(time.RFC3339)
	exp := now.Add(inviteDuration).Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		`INSERT INTO admins (username, password_hash, email, created_at) VALUES (?, '', ?, ?)`,
		username, normalizedEmail, ts,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			if strings.Contains(strings.ToLower(err.Error()), "email") {
				return nil, "", ErrEmailExists
			}
			return nil, "", ErrAlreadyExists
		}
		return nil, "", err
	}
	adminID, err := res.LastInsertId()
	if err != nil {
		return nil, "", err
	}
	_, _ = tx.Exec(`DELETE FROM admin_invites WHERE expires_at < ?`, ts)
	if _, err := tx.Exec(
		`INSERT INTO admin_invites (token_hash, admin_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		HashToken(raw), adminID, exp, ts,
	); err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return &Admin{
		ID:        adminID,
		Username:  username,
		Email:     normalizedEmail,
		Pending:   true,
		CreatedAt: now,
	}, raw, nil
}

// CreatePasswordReset creates (or replaces) a single-use password reset token for an admin.
func (s *Store) CreatePasswordReset(adminID int64, now time.Time) (string, error) {
	raw, err := GenerateToken()
	if err != nil {
		return "", err
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	ts := now.Format(time.RFC3339)
	exp := now.Add(passwordResetDuration).Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM admins WHERE id = ?`, adminID).Scan(&exists); err != nil {
		return "", err
	}
	if exists == 0 {
		return "", ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM admin_password_resets WHERE admin_id = ?`, adminID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM admin_password_resets WHERE expires_at < ?`, ts); err != nil {
		return "", err
	}
	if _, err := tx.Exec(
		`INSERT INTO admin_password_resets (token_hash, admin_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		HashToken(raw), adminID, exp, ts,
	); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return raw, nil
}

const (
	adminInvitesTable        = "admin_invites"
	adminPasswordResetsTable = "admin_password_resets"
)

func (s *Store) getTokenAdmin(table, raw string, now time.Time) (*Admin, error) {
	if raw == "" {
		return nil, ErrNotFound
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	tokenHash := HashToken(raw)
	var adminID int64
	var expStr string
	err := s.db.QueryRow(
		fmt.Sprintf(`SELECT admin_id, expires_at FROM %s WHERE token_hash = ?`, table), tokenHash,
	).Scan(&adminID, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || now.After(exp) {
		_, _ = s.db.Exec(fmt.Sprintf(`DELETE FROM %s WHERE token_hash = ?`, table), tokenHash)
		return nil, ErrNotFound
	}
	return s.GetAdminByID(adminID)
}

// GetAdminInvite returns the pending admin for a valid invitation token.
func (s *Store) GetAdminInvite(raw string, now time.Time) (*Admin, error) {
	return s.getTokenAdmin(adminInvitesTable, raw, now)
}

// GetPasswordReset returns the admin for a valid password reset token.
func (s *Store) GetPasswordReset(raw string, now time.Time) (*Admin, error) {
	return s.getTokenAdmin(adminPasswordResetsTable, raw, now)
}

func (s *Store) redeemToken(table, raw, newHash string, now time.Time) (*Admin, error) {
	if raw == "" {
		return nil, ErrNotFound
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	tokenHash := HashToken(raw)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var adminID int64
	var expStr string
	err = tx.QueryRow(
		fmt.Sprintf(`SELECT admin_id, expires_at FROM %s WHERE token_hash = ?`, table), tokenHash,
	).Scan(&adminID, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || now.After(exp) {
		_, _ = tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE token_hash = ?`, table), tokenHash)
		_ = tx.Commit()
		return nil, ErrNotFound
	}
	res, err := tx.Exec(`UPDATE admins SET password_hash = ? WHERE id = ?`, newHash, adminID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM web_sessions WHERE admin_id = ?`, adminID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM admin_invites WHERE admin_id = ?`, adminID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM admin_password_resets WHERE admin_id = ?`, adminID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetAdminByID(adminID)
}

// RedeemAdminInvite sets the initial password for an invited account and consumes the token.
func (s *Store) RedeemAdminInvite(raw, newHash string, now time.Time) (*Admin, error) {
	return s.redeemToken(adminInvitesTable, raw, newHash, now)
}

// RedeemPasswordReset sets a new password via a reset token and consumes the token.
func (s *Store) RedeemPasswordReset(raw, newHash string, now time.Time) (*Admin, error) {
	return s.redeemToken(adminPasswordResetsTable, raw, newHash, now)
}

func (s *Store) CreateWebSession(adminID int64) (rawToken string, sess WebSession, err error) {
	rawToken, err = GenerateToken()
	if err != nil {
		return "", WebSession{}, err
	}
	csrf, err := GenerateToken()
	if err != nil {
		return "", WebSession{}, err
	}
	now := time.Now().UTC()
	exp := now.Add(sessionDuration)
	tokenHash := HashToken(rawToken)

	_, err = s.db.Exec(
		`INSERT INTO web_sessions (token_hash, admin_id, csrf_token, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		tokenHash, adminID, csrf, exp.Format(time.RFC3339), now.Format(time.RFC3339),
	)
	if err != nil {
		return "", WebSession{}, err
	}
	sess = WebSession{
		TokenHash: tokenHash,
		AdminID:   adminID,
		CSRFToken: csrf,
		ExpiresAt: exp,
	}
	return rawToken, sess, nil
}

func (s *Store) GetWebSession(rawToken string) (*WebSession, error) {
	if rawToken == "" {
		return nil, ErrNotFound
	}
	tokenHash := HashToken(rawToken)
	var ws WebSession
	var expStr string
	err := s.db.QueryRow(`
		SELECT s.token_hash, s.admin_id, a.username, s.csrf_token, s.expires_at
		FROM web_sessions s
		JOIN admins a ON a.id = s.admin_id
		WHERE s.token_hash = ?`, tokenHash,
	).Scan(&ws.TokenHash, &ws.AdminID, &ws.Username, &ws.CSRFToken, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	ws.ExpiresAt, _ = time.Parse(time.RFC3339, expStr)
	if time.Now().UTC().After(ws.ExpiresAt) {
		_, _ = s.db.Exec(`DELETE FROM web_sessions WHERE token_hash = ?`, tokenHash)
		return nil, ErrNotFound
	}
	return &ws, nil
}

func (s *Store) DeleteWebSession(rawToken string) error {
	if rawToken == "" {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM web_sessions WHERE token_hash = ?`, HashToken(rawToken))
	return err
}

func (s *Store) CleanupExpiredSessions() {
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`DELETE FROM web_sessions WHERE expires_at < ?`, now)
	_, _ = s.db.Exec(`DELETE FROM admin_invites WHERE expires_at < ?`, now)
	_, _ = s.db.Exec(`DELETE FROM admin_password_resets WHERE expires_at < ?`, now)
	_, _ = s.db.Exec(`DELETE FROM web_2fa_challenges WHERE expires_at < ?`, now)
}

// --- Profiles ---

// MakeSlug generates a URL-safe lowercase ID from a display name.
func MakeSlug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	repl := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", " ", "-")
	s = repl.Replace(s)
	s = slugUnsafeRe.ReplaceAllString(s, "")
	s = strings.Trim(s, "-_")
	if s == "" {
		s = "kind"
	}
	return s
}

func (s *Store) SaveProfile(p Profile, isNew bool) (int64, error) {
	p.ID = MakeSlug(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return 0, errors.New("Name darf nicht leer sein")
	}
	if p.GraceMinutes < 0 || p.GraceMinutes > 30 {
		return 0, errors.New("Karenzzeit muss zwischen 0 und 30 Minuten liegen")
	}
	if p.DailyLimitsMin == nil {
		p.DailyLimitsMin = map[string]int{}
	}
	if p.Windows == nil {
		p.Windows = map[string][][2]string{}
	}
	if err := policy.ValidateDailyLimits(p.DailyLimitsMin); err != nil {
		return 0, err
	}
	if err := policy.ValidateWindows(p.Windows); err != nil {
		return 0, err
	}

	limitsJSON, err := json.Marshal(p.DailyLimitsMin)
	if err != nil {
		return 0, err
	}
	windowsJSON, err := json.Marshal(p.Windows)
	if err != nil {
		return 0, err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if isNew {
		var lockedArg any
		if p.LockedUntil != nil {
			lockedArg = p.LockedUntil.UTC().Format(time.RFC3339)
		}
		_, err = tx.Exec(
			`INSERT INTO profiles (id, name, daily_limits_json, windows_json, grace_minutes, locked_until, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Name, string(limitsJSON), string(windowsJSON), p.GraceMinutes, lockedArg, nowStr, nowStr,
		)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY") {
				return 0, ErrAlreadyExists
			}
			return 0, err
		}
	} else {
		res, err := tx.Exec(
			`UPDATE profiles SET name = ?, daily_limits_json = ?, windows_json = ?, grace_minutes = ?, updated_at = ? WHERE id = ?`,
			p.Name, string(limitsJSON), string(windowsJSON), p.GraceMinutes, nowStr, p.ID,
		)
		if err != nil {
			return 0, err
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			return 0, ErrNotFound
		}
	}

	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return ver, nil
}

func (s *Store) DeleteProfile(id string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM profiles WHERE id = ?`, id)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, err
	}
	return ver, tx.Commit()
}

func (s *Store) GetProfile(id string) (*Profile, error) {
	row := s.db.QueryRow(
		`SELECT id, name, daily_limits_json, windows_json, grace_minutes, locked_until, created_at, updated_at
		 FROM profiles WHERE id = ?`, id,
	)
	return scanProfile(row)
}

func (s *Store) ListProfiles() ([]Profile, error) {
	rows, err := s.db.Query(
		`SELECT id, name, daily_limits_json, windows_json, grace_minutes, locked_until, created_at, updated_at
		 FROM profiles ORDER BY name COLLATE NOCASE ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanProfile(r rowScanner) (*Profile, error) {
	var p Profile
	var limitsJSON, windowsJSON, createdStr, updatedStr string
	var lockedStr sql.NullString
	if err := r.Scan(&p.ID, &p.Name, &limitsJSON, &windowsJSON, &p.GraceMinutes, &lockedStr, &createdStr, &updatedStr); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.DailyLimitsMin = map[string]int{}
	p.Windows = map[string][][2]string{}
	_ = json.Unmarshal([]byte(limitsJSON), &p.DailyLimitsMin)
	_ = json.Unmarshal([]byte(windowsJSON), &p.Windows)
	if lockedStr.Valid && lockedStr.String != "" {
		if t, err := time.Parse(time.RFC3339, lockedStr.String); err == nil {
			p.LockedUntil = &t
		}
	}
	p.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	p.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)
	return &p, nil
}

// AdjustBonus adds deltaMin (positive or negative) to the profile's bonus for date.
func (s *Store) AdjustBonus(profileID, date string, deltaMin int) (newBonus int, policyVersion int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM profiles WHERE id = ?`, profileID).Scan(&exists); err != nil || exists == 0 {
		return 0, 0, ErrNotFound
	}

	var cur int
	err = tx.QueryRow(`SELECT bonus_min FROM daily_bonuses WHERE profile_id = ? AND date = ?`, profileID, date).Scan(&cur)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, err
	}
	newBonus = cur + deltaMin
	if newBonus < -1440 {
		newBonus = -1440
	}
	if newBonus > 1440 {
		newBonus = 1440
	}

	_, err = tx.Exec(
		`INSERT INTO daily_bonuses (profile_id, date, bonus_min) VALUES (?, ?, ?)
		 ON CONFLICT(profile_id, date) DO UPDATE SET bonus_min = excluded.bonus_min`,
		profileID, date, newBonus,
	)
	if err != nil {
		return 0, 0, err
	}

	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return newBonus, ver, nil
}

// SetBonus sets the exact bonus_min for a profile on a given date (idempotent for automations).
func (s *Store) SetBonus(profileID, date string, bonusMin int) (newBonus int, policyVersion int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM profiles WHERE id = ?`, profileID).Scan(&exists); err != nil || exists == 0 {
		return 0, 0, ErrNotFound
	}

	if bonusMin < -1440 {
		bonusMin = -1440
	}
	if bonusMin > 1440 {
		bonusMin = 1440
	}

	_, err = tx.Exec(
		`INSERT INTO daily_bonuses (profile_id, date, bonus_min) VALUES (?, ?, ?)
		 ON CONFLICT(profile_id, date) DO UPDATE SET bonus_min = excluded.bonus_min`,
		profileID, date, bonusMin,
	)
	if err != nil {
		return 0, 0, err
	}

	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return bonusMin, ver, nil
}

// SetProfileLock sets or clears locked_until for a profile.
func (s *Store) SetProfileLock(profileID string, lockedUntil *time.Time) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var arg any
	if lockedUntil != nil {
		arg = lockedUntil.UTC().Format(time.RFC3339)
	}
	res, err := tx.Exec(
		`UPDATE profiles SET locked_until = ?, updated_at = ? WHERE id = ?`,
		arg, time.Now().UTC().Format(time.RFC3339), profileID,
	)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, err
	}
	return ver, tx.Commit()
}

// --- Clients & Mappings ---

func (s *Store) CreateClient(name string) (client Client, rawToken string, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Client{}, "", errors.New("Client-Name darf nicht leer sein")
	}
	rawToken, err = GenerateToken()
	if err != nil {
		return Client{}, "", err
	}
	idTok, err := GenerateToken()
	if err != nil {
		return Client{}, "", err
	}
	id := MakeSlug(name) + "-" + strings.ToLower(idTok[:6])
	now := time.Now().UTC()
	hash := HashToken(rawToken)

	_, err = s.db.Exec(
		`INSERT INTO clients (id, name, token_hash, created_at) VALUES (?, ?, ?, ?)`,
		id, name, hash, now.Format(time.RFC3339),
	)
	if err != nil {
		return Client{}, "", err
	}
	return Client{
		ID:        id,
		Name:      name,
		TokenHash: hash,
		CreatedAt: now,
	}, rawToken, nil
}

func (s *Store) RotateClientToken(clientID string) (string, error) {
	rawToken, err := GenerateToken()
	if err != nil {
		return "", err
	}
	res, err := s.db.Exec(`UPDATE clients SET token_hash = ? WHERE id = ?`, HashToken(rawToken), clientID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return rawToken, nil
}

func (s *Store) DeleteClient(clientID string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM clients WHERE id = ?`, clientID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, err
	}
	return ver, tx.Commit()
}

func (s *Store) AuthenticateClient(rawToken string) (*Client, error) {
	if rawToken == "" {
		return nil, ErrNotFound
	}
	targetHash := HashToken(rawToken)
	var c Client
	var lastSeen sql.NullString
	var createdStr string
	err := s.db.QueryRow(
		`SELECT id, name, token_hash, last_seen, created_at FROM clients WHERE token_hash = ?`,
		targetHash,
	).Scan(&c.ID, &c.Name, &c.TokenHash, &lastSeen, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !ConstantTimeEqualStrings(c.TokenHash, targetHash) {
		return nil, ErrNotFound
	}
	if lastSeen.Valid && lastSeen.String != "" {
		if t, err := time.Parse(time.RFC3339, lastSeen.String); err == nil {
			c.LastSeen = &t
		}
	}
	c.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	return &c, nil
}

func (s *Store) TouchClientLastSeen(clientID string, now time.Time) {
	_, _ = s.db.Exec(`UPDATE clients SET last_seen = ? WHERE id = ?`, now.UTC().Format(time.RFC3339), clientID)
}

func (s *Store) ListClients() ([]Client, error) {
	rows, err := s.db.Query(`SELECT id, name, token_hash, last_seen, created_at FROM clients ORDER BY name COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var clients []Client
	byID := map[string]int{}
	for rows.Next() {
		var c Client
		var lastSeen sql.NullString
		var createdStr string
		if err := rows.Scan(&c.ID, &c.Name, &c.TokenHash, &lastSeen, &createdStr); err != nil {
			return nil, err
		}
		if lastSeen.Valid && lastSeen.String != "" {
			if t, err := time.Parse(time.RFC3339, lastSeen.String); err == nil {
				c.LastSeen = &t
			}
		}
		c.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		byID[c.ID] = len(clients)
		clients = append(clients, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	mRows, err := s.db.Query(`
		SELECT cu.client_id, c.name, cu.linux_username, cu.profile_id, p.name
		FROM client_users cu
		JOIN clients c ON c.id = cu.client_id
		JOIN profiles p ON p.id = cu.profile_id
		ORDER BY cu.linux_username ASC`)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()
	for mRows.Next() {
		var m ClientMapping
		if err := mRows.Scan(&m.ClientID, &m.ClientName, &m.LinuxUsername, &m.ProfileID, &m.ProfileName); err != nil {
			return nil, err
		}
		if idx, ok := byID[m.ClientID]; ok {
			clients[idx].Mappings = append(clients[idx].Mappings, m)
		}
	}
	return clients, mRows.Err()
}

func (s *Store) UpsertClientMapping(clientID, linuxUsername, profileID string) (int64, error) {
	linuxUsername = strings.TrimSpace(linuxUsername)
	if linuxUsername == "" {
		return 0, errors.New("Linux-Benutzername darf nicht leer sein")
	}
	if linuxUsername == "root" {
		return 0, errors.New("root darf nicht zugeordnet werden")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(
		`INSERT INTO client_users (client_id, linux_username, profile_id) VALUES (?, ?, ?)
		 ON CONFLICT(client_id, linux_username) DO UPDATE SET profile_id = excluded.profile_id`,
		clientID, linuxUsername, profileID,
	)
	if err != nil {
		return 0, err
	}
	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, err
	}
	return ver, tx.Commit()
}

func (s *Store) DeleteClientMapping(clientID, linuxUsername string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`DELETE FROM client_users WHERE client_id = ? AND linux_username = ?`, clientID, linuxUsername)
	if err != nil {
		return 0, err
	}
	ver, err := s.bumpPolicyVersionTx(tx)
	if err != nil {
		return 0, err
	}
	return ver, tx.Commit()
}

// --- Client Protocol Queries ---

// BuildClientPolicy constructs the full PolicyResponse for a given client PC.
func (s *Store) BuildClientPolicy(clientID string, loc *time.Location, now time.Time) (protocol.PolicyResponse, error) {
	localNow := now.In(loc)
	today := localNow.Format("2006-01-02")

	ver, err := s.PolicyVersion()
	if err != nil {
		return protocol.PolicyResponse{}, err
	}

	rows, err := s.db.Query(`
		SELECT cu.linux_username, p.id, p.name, p.daily_limits_json, p.windows_json, p.grace_minutes, p.locked_until,
		       COALESCE(b.bonus_min, 0),
		       COALESCE((SELECT SUM(u.used_sec) FROM client_usage u WHERE u.profile_id = p.id AND u.date = ? AND u.client_id != ?), 0)
		FROM client_users cu
		JOIN profiles p ON p.id = cu.profile_id
		LEFT JOIN daily_bonuses b ON b.profile_id = p.id AND b.date = ?
		WHERE cu.client_id = ?`,
		today, clientID, today, clientID,
	)
	if err != nil {
		return protocol.PolicyResponse{}, err
	}
	defer rows.Close()

	users := map[string]protocol.UserPolicy{}
	for rows.Next() {
		var linuxUser, profileID, name, limitsJSON, windowsJSON string
		var graceMin, bonusMin, elsewhereSec int
		var lockedStr sql.NullString
		if err := rows.Scan(&linuxUser, &profileID, &name, &limitsJSON, &windowsJSON, &graceMin, &lockedStr, &bonusMin, &elsewhereSec); err != nil {
			return protocol.PolicyResponse{}, err
		}
		up := protocol.UserPolicy{
			ProfileID:        profileID,
			DisplayName:      name,
			DailyLimitsMin:   map[string]int{},
			Windows:          map[string][][2]string{},
			BonusMinToday:    bonusMin,
			UsedElsewhereSec: elsewhereSec,
			GraceMinutes:     graceMin,
		}
		_ = json.Unmarshal([]byte(limitsJSON), &up.DailyLimitsMin)
		_ = json.Unmarshal([]byte(windowsJSON), &up.Windows)
		if lockedStr.Valid && lockedStr.String != "" {
			if t, err := time.Parse(time.RFC3339, lockedStr.String); err == nil {
				tLocal := t.In(loc)
				up.LockedUntil = &tLocal
			}
		}
		users[linuxUser] = up
	}
	if err := rows.Err(); err != nil {
		return protocol.PolicyResponse{}, err
	}

	return protocol.PolicyResponse{
		Version:    ver,
		ServerTime: localNow,
		Timezone:   loc.String(),
		Date:       today,
		Users:      users,
	}, nil
}

// RecordHeartbeat updates cumulative daily usage reported by a client and returns
// the current policy_version and used_elsewhere_sec per mapped Linux user.
func (s *Store) RecordHeartbeat(clientID string, req protocol.HeartbeatRequest, loc *time.Location, now time.Time) (protocol.HeartbeatResponse, error) {
	localNow := now.In(loc)
	today := localNow.Format("2006-01-02")
	date := req.Date
	if date == "" {
		date = today
	}

	activeSet := map[string]bool{}
	for _, u := range req.ActiveUsers {
		activeSet[u] = true
	}
	lockedSet := map[string]bool{}
	for _, u := range req.LockedUsers {
		lockedSet[u] = true
	}

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.HeartbeatResponse{}, err
	}
	defer tx.Rollback()

	nowUTC := now.UTC().Format(time.RFC3339)
	if _, err := tx.Exec(`UPDATE clients SET last_seen = ? WHERE id = ?`, nowUTC, clientID); err != nil {
		return protocol.HeartbeatResponse{}, err
	}

	// Load mappings for this client.
	mRows, err := tx.Query(`SELECT linux_username, profile_id FROM client_users WHERE client_id = ?`, clientID)
	if err != nil {
		return protocol.HeartbeatResponse{}, err
	}
	mappings := map[string]string{}
	for mRows.Next() {
		var linuxUser, profileID string
		if err := mRows.Scan(&linuxUser, &profileID); err != nil {
			mRows.Close()
			return protocol.HeartbeatResponse{}, err
		}
		mappings[linuxUser] = profileID
	}
	mRows.Close()

	// Aggregate usage per profile on this client (usually 1:1, handled cleanly even if multiple usernames map to one profile).
	profileUsage := map[string]int{}
	profileActive := map[string]bool{}
	profileLocked := map[string]bool{}
	for linuxUser, profileID := range mappings {
		if sec, ok := req.UsageSec[linuxUser]; ok && sec >= 0 {
			profileUsage[profileID] += sec
		}
		if activeSet[linuxUser] {
			profileActive[profileID] = true
		}
		if lockedSet[linuxUser] {
			profileLocked[profileID] = true
		}
	}

	for profileID := range profileUsage {
		act := 0
		if profileActive[profileID] {
			act = 1
		}
		lck := 0
		if profileLocked[profileID] {
			lck = 1
		}
		// Keep monotonic maximum within the same day to avoid losing seconds on client restart,
		// while still updating active/locked status.
		_, err := tx.Exec(`
			INSERT INTO client_usage (client_id, profile_id, date, used_sec, active, locked, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(client_id, profile_id, date) DO UPDATE SET
				used_sec = MAX(client_usage.used_sec, excluded.used_sec),
				active = excluded.active,
				locked = excluded.locked,
				updated_at = excluded.updated_at`,
			clientID, profileID, date, profileUsage[profileID], act, lck, nowUTC,
		)
		if err != nil {
			return protocol.HeartbeatResponse{}, err
		}
	}

	// Ensure mapped profiles not present in req.UsageSec still clear stale active/locked flags if needed.
	for _, profileID := range mappings {
		if _, seen := profileUsage[profileID]; seen {
			continue
		}
		act := 0
		if profileActive[profileID] {
			act = 1
		}
		lck := 0
		if profileLocked[profileID] {
			lck = 1
		}
		_, _ = tx.Exec(`
			UPDATE client_usage SET active = ?, locked = ?, updated_at = ?
			WHERE client_id = ? AND profile_id = ? AND date = ?`,
			act, lck, nowUTC, clientID, profileID, date,
		)
	}

	// Compute used_elsewhere_sec for each mapped Linux user for today.
	elsewhere := map[string]int{}
	for linuxUser, profileID := range mappings {
		var sum int
		err := tx.QueryRow(
			`SELECT COALESCE(SUM(used_sec), 0) FROM client_usage WHERE profile_id = ? AND date = ? AND client_id != ?`,
			profileID, today, clientID,
		).Scan(&sum)
		if err != nil {
			return protocol.HeartbeatResponse{}, err
		}
		elsewhere[linuxUser] = sum
	}

	var ver int64
	_ = tx.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'policy_version'`).Scan(&ver)
	if ver == 0 {
		ver = 1
	}

	if err := tx.Commit(); err != nil {
		return protocol.HeartbeatResponse{}, err
	}

	return protocol.HeartbeatResponse{
		PolicyVersion:    ver,
		ServerTime:       localNow,
		Date:             today,
		UsedElsewhereSec: elsewhere,
	}, nil
}

// GetDashboardStates builds live dashboard cards for all child profiles.
func (s *Store) GetDashboardStates(loc *time.Location, now time.Time) ([]ProfileDashboardState, error) {
	localNow := now.In(loc)
	today := localNow.Format("2006-01-02")
	onlineCutoff := now.UTC().Add(-90 * time.Second)

	profiles, err := s.ListProfiles()
	if err != nil {
		return nil, err
	}

	// Fetch today's bonuses.
	bonuses := map[string]int{}
	bRows, err := s.db.Query(`SELECT profile_id, bonus_min FROM daily_bonuses WHERE date = ?`, today)
	if err != nil {
		return nil, err
	}
	for bRows.Next() {
		var pid string
		var bmin int
		if err := bRows.Scan(&pid, &bmin); err == nil {
			bonuses[pid] = bmin
		}
	}
	bRows.Close()

	// Fetch today's usage per profile + client.
	totalUsed := map[string]int{}
	activeClients := map[string][]string{}
	uRows, err := s.db.Query(`
		SELECT u.profile_id, c.name, u.used_sec, u.active, c.last_seen
		FROM client_usage u
		JOIN clients c ON c.id = u.client_id
		WHERE u.date = ?`, today)
	if err != nil {
		return nil, err
	}
	for uRows.Next() {
		var pid, cname string
		var sec, active int
		var lastSeen sql.NullString
		if err := uRows.Scan(&pid, &cname, &sec, &active, &lastSeen); err == nil {
			totalUsed[pid] += sec
			if active == 1 && lastSeen.Valid {
				if t, err := time.Parse(time.RFC3339, lastSeen.String); err == nil && t.After(onlineCutoff) {
					activeClients[pid] = append(activeClients[pid], cname)
				}
			}
		}
	}
	uRows.Close()

	// Fetch mappings + online status per client.
	mappingsByProfile := map[string][]ClientMapping{}
	onlineClientsByProfile := map[string][]string{}
	seenOnline := map[string]map[string]bool{}
	mRows, err := s.db.Query(`
		SELECT cu.client_id, c.name, cu.linux_username, cu.profile_id, p.name, c.last_seen
		FROM client_users cu
		JOIN clients c ON c.id = cu.client_id
		JOIN profiles p ON p.id = cu.profile_id
		ORDER BY c.name COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	for mRows.Next() {
		var m ClientMapping
		var lastSeen sql.NullString
		if err := mRows.Scan(&m.ClientID, &m.ClientName, &m.LinuxUsername, &m.ProfileID, &m.ProfileName, &lastSeen); err == nil {
			mappingsByProfile[m.ProfileID] = append(mappingsByProfile[m.ProfileID], m)
			if lastSeen.Valid {
				if t, err := time.Parse(time.RFC3339, lastSeen.String); err == nil && t.After(onlineCutoff) {
					if seenOnline[m.ProfileID] == nil {
						seenOnline[m.ProfileID] = map[string]bool{}
					}
					if !seenOnline[m.ProfileID][m.ClientID] {
						seenOnline[m.ProfileID][m.ClientID] = true
						onlineClientsByProfile[m.ProfileID] = append(onlineClientsByProfile[m.ProfileID], m.ClientName)
					}
				}
			}
		}
	}
	mRows.Close()

	states := make([]ProfileDashboardState, 0, len(profiles))
	for _, p := range profiles {
		bonus := bonuses[p.ID]
		used := totalUsed[p.ID]
		up := protocol.UserPolicy{
			ProfileID:      p.ID,
			DisplayName:    p.Name,
			DailyLimitsMin: p.DailyLimitsMin,
			Windows:        p.Windows,
			BonusMinToday:  bonus,
			LockedUntil:    p.LockedUntil,
			GraceMinutes:   p.GraceMinutes,
		}
		dec := policy.Evaluate(up, today, used, localNow)
		states = append(states, ProfileDashboardState{
			Profile:       p,
			BonusMinToday: bonus,
			TotalUsedSec:  used,
			Decision:      dec,
			ActiveClients: activeClients[p.ID],
			OnlineClients: onlineClientsByProfile[p.ID],
			MappedClients: mappingsByProfile[p.ID],
		})
	}
	return states, nil
}

// GetRecentUsageByProfile returns the last `days` local calendar days (oldest -> newest, ending at now's local date)
// of per-computer usage for every profile, plus a deterministic ordered list of all client IDs seen or configured.
func (s *Store) GetRecentUsageByProfile(loc *time.Location, now time.Time, days int) (map[string][]DayUsageSummary, []Client, error) {
	if days < 1 {
		days = 7
	}
	localNow := now.In(loc)
	todayMidnight := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	startDay := todayMidnight.AddDate(0, 0, -(days - 1))
	startStr := startDay.Format("2006-01-02")
	endStr := todayMidnight.Format("2006-01-02")

	clients, err := s.ListClients()
	if err != nil {
		return nil, nil, err
	}

	rows, err := s.db.Query(`
		SELECT u.profile_id, u.date, u.client_id, c.name, u.used_sec
		FROM client_usage u
		JOIN clients c ON c.id = u.client_id
		WHERE u.date >= ? AND u.date <= ? AND u.used_sec > 0
		ORDER BY u.date ASC, c.name COLLATE NOCASE ASC`,
		startStr, endStr,
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	// profileID -> date -> []ClientDayUsage
	raw := map[string]map[string][]ClientDayUsage{}
	for rows.Next() {
		var pid, dateStr, cid, cname string
		var sec int
		if err := rows.Scan(&pid, &dateStr, &cid, &cname, &sec); err != nil {
			return nil, nil, err
		}
		if raw[pid] == nil {
			raw[pid] = map[string][]ClientDayUsage{}
		}
		raw[pid][dateStr] = append(raw[pid][dateStr], ClientDayUsage{
			ClientID:   cid,
			ClientName: cname,
			UsedSec:    sec,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	profiles, err := s.ListProfiles()
	if err != nil {
		return nil, nil, err
	}

	result := make(map[string][]DayUsageSummary, len(profiles))
	for _, p := range profiles {
		series := make([]DayUsageSummary, 0, days)
		byDate := raw[p.ID]
		for i := 0; i < days; i++ {
			d := startDay.AddDate(0, 0, i)
			ds := d.Format("2006-01-02")
			entries := byDate[ds]
			total := 0
			for _, e := range entries {
				total += e.UsedSec
			}
			series = append(series, DayUsageSummary{
				Date:     ds,
				Time:     d,
				TotalSec: total,
				Clients:  entries,
			})
		}
		result[p.ID] = series
	}
	return result, clients, nil
}

// --- Admin API Tokens (Home Assistant / Automations) ---

func (s *Store) CreateAPIToken(name string) (APIToken, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return APIToken{}, "", errors.New("Token-Name darf nicht leer sein")
	}
	rawToken, err := GenerateToken()
	if err != nil {
		return APIToken{}, "", err
	}
	idTok, err := GenerateToken()
	if err != nil {
		return APIToken{}, "", err
	}
	id := MakeSlug(name) + "-" + strings.ToLower(idTok[:6])
	now := time.Now().UTC()
	hash := HashToken(rawToken)

	_, err = s.db.Exec(
		`INSERT INTO api_tokens (id, name, token_hash, created_at) VALUES (?, ?, ?, ?)`,
		id, name, hash, now.Format(time.RFC3339),
	)
	if err != nil {
		return APIToken{}, "", err
	}
	return APIToken{
		ID:        id,
		Name:      name,
		TokenHash: hash,
		CreatedAt: now,
	}, rawToken, nil
}

func (s *Store) ListAPITokens() ([]APIToken, error) {
	rows, err := s.db.Query(`SELECT id, name, token_hash, last_seen, created_at FROM api_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		var t APIToken
		var lastSeen sql.NullString
		var createdStr string
		if err := rows.Scan(&t.ID, &t.Name, &t.TokenHash, &lastSeen, &createdStr); err != nil {
			return nil, err
		}
		if lastSeen.Valid && lastSeen.String != "" {
			if ts, err := time.Parse(time.RFC3339, lastSeen.String); err == nil {
				t.LastSeen = &ts
			}
		}
		t.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIToken(id string) error {
	res, err := s.db.Exec(`DELETE FROM api_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) AuthenticateAPIToken(rawToken string, now time.Time) (*APIToken, error) {
	if rawToken == "" {
		return nil, ErrNotFound
	}
	targetHash := HashToken(rawToken)
	var t APIToken
	var lastSeen sql.NullString
	var createdStr string
	err := s.db.QueryRow(
		`SELECT id, name, token_hash, last_seen, created_at FROM api_tokens WHERE token_hash = ?`,
		targetHash,
	).Scan(&t.ID, &t.Name, &t.TokenHash, &lastSeen, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !ConstantTimeEqualStrings(t.TokenHash, targetHash) {
		return nil, ErrNotFound
	}
	if lastSeen.Valid && lastSeen.String != "" {
		if ts, err := time.Parse(time.RFC3339, lastSeen.String); err == nil {
			t.LastSeen = &ts
		}
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	_, _ = s.db.Exec(`UPDATE api_tokens SET last_seen = ? WHERE id = ?`, now.UTC().Format(time.RFC3339), t.ID)
	return &t, nil
}
