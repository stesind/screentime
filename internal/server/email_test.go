package server

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMailer struct {
	mu       sync.Mutex
	messages []MailMessage
	err      error
}

func (f *fakeMailer) Send(_ context.Context, msg MailMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.messages = append(f.messages, msg)
	return nil
}

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages)
}

func (f *fakeMailer) last(t *testing.T) MailMessage {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) == 0 {
		t.Fatal("expected at least one sent email")
	}
	return f.messages[len(f.messages)-1]
}

func newMailTestServer(t *testing.T, nowFn func() time.Time, mailer Mailer) (*Server, *Store) {
	t.Helper()
	store, err := OpenStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		loc = time.FixedZone("CET", 3600)
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	cfg := Config{
		Location:     loc,
		TrustProxy:   true,
		Logger:       log.New(io.Discard, "", 0),
		SSEKeepalive: 500 * time.Millisecond,
		Now:          nowFn,
		Mailer:       mailer,
	}
	if mailer != nil {
		cfg.PublicURL = "https://screentime.test"
	}
	srv, err := New(store, cfg)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	return srv, store
}

func mustCreateAdmin(t *testing.T, store *Store, username, email, password string) *Admin {
	t.Helper()
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := store.CreateAdminWithEmail(username, email, hash); err != nil {
		t.Fatalf("CreateAdminWithEmail: %v", err)
	}
	admin, err := store.GetAdminByUsername(username)
	if err != nil {
		t.Fatalf("GetAdminByUsername: %v", err)
	}
	return admin
}

func mustSession(t *testing.T, store *Store, adminID int64) (*http.Cookie, *WebSession) {
	t.Helper()
	raw, sess, err := store.CreateWebSession(adminID)
	if err != nil {
		t.Fatalf("CreateWebSession: %v", err)
	}
	return &http.Cookie{Name: sessionCookieName, Value: raw}, &sess
}

func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func postFormRequest(t *testing.T, client *http.Client, target string, form url.Values, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("POST", target, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("NewRequest POST %s: %v", target, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

func getRequest(t *testing.T, client *http.Client, target string, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		t.Fatalf("NewRequest GET %s: %v", target, err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

func extractToken(t *testing.T, body, prefix string) string {
	t.Helper()
	re := regexp.MustCompile(regexp.QuoteMeta("https://screentime.test/"+prefix+"/") + `([A-Za-z0-9_-]+)`)
	m := re.FindStringSubmatch(body)
	if len(m) < 2 {
		t.Fatalf("could not extract %s token from email body:\n%s", prefix, body)
	}
	return m[1]
}

func TestNormalizeEmailAndPublicURL(t *testing.T) {
	valid := []string{"eltern@example.com", " Mama@Example.COM ", "a.b+tag@sub.example.org"}
	for _, in := range valid {
		got, err := NormalizeEmail(in)
		if err != nil {
			t.Fatalf("NormalizeEmail(%q): %v", in, err)
		}
		if got != strings.ToLower(strings.TrimSpace(in)) {
			t.Fatalf("NormalizeEmail(%q) = %q", in, got)
		}
	}
	for _, in := range []string{"", "nope", "a@", "@example.com", "a b@example.com", "Name <a@example.com>", "a@example.com\r\nBcc: x@y.de"} {
		if _, err := NormalizeEmail(in); err == nil {
			t.Fatalf("NormalizeEmail(%q) should fail", in)
		}
	}
	if got, err := NormalizePublicURL("https://screentime.example.com/"); err != nil || got != "https://screentime.example.com" {
		t.Fatalf("NormalizePublicURL valid: got %q err=%v", got, err)
	}
	for _, in := range []string{"", "screentime.example.com", "ftp://x", "https://x/path", "https://user@x"} {
		if _, err := NormalizePublicURL(in); err == nil {
			t.Fatalf("NormalizePublicURL(%q) should fail", in)
		}
	}
}

func TestEmailInvitationFlow(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	mailer := &fakeMailer{}
	srv, store := newMailTestServer(t, func() time.Time { return now }, mailer)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := noRedirectClient()

	parent := mustCreateAdmin(t, store, "eltern", "eltern@example.com", "Geheim1234!")
	sessionCookie, sess := mustSession(t, store, parent.ID)
	csrfForm := func(values map[string]string) url.Values {
		v := url.Values{"csrf_token": {sess.CSRFToken}}
		for k, val := range values {
			v.Set(k, val)
		}
		return v
	}

	// Create an email invitation; the address is normalized and the admin starts pending.
	resp, body := postFormRequest(t, client, ts.URL+"/settings/admins/invite", csrfForm(map[string]string{
		"username": "mama",
		"email":    " Mama@Example.COM ",
	}), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "flash=") {
		t.Fatalf("invite create: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if mailer.count() != 1 {
		t.Fatalf("expected one invitation email, got %d", mailer.count())
	}
	mail := mailer.last(t)
	if mail.To != "mama@example.com" || !strings.Contains(mail.Subject, "mama") {
		t.Fatalf("unexpected invitation email: %+v", mail)
	}
	inviteToken := extractToken(t, mail.Body, "invite")
	mama, err := store.GetAdminByUsername("mama")
	if err != nil {
		t.Fatalf("expected pending admin: %v", err)
	}
	if !mama.Pending || mama.Email != "mama@example.com" {
		t.Fatalf("expected pending admin with normalized email, got %+v", mama)
	}
	if VerifyPassword("", mama.PasswordHash) {
		t.Fatal("pending admin must not have a usable password hash")
	}

	// Pending accounts cannot log in and appear as pending in settings.
	resp, _ = postFormRequest(t, client, ts.URL+"/login", url.Values{"username": {"mama"}, "password": {"anything-123"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected pending login to fail with 401, got %d", resp.StatusCode)
	}
	resp, body = getRequest(t, client, ts.URL+"/settings", sessionCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "mama@example.com") || !strings.Contains(body, "Einladung offen") {
		t.Fatalf("expected pending admin and email in settings, status=%d", resp.StatusCode)
	}
	if !strings.Contains(body, `action="/settings/admins/invite"`) {
		t.Fatal("expected email invite form in settings when mailer is configured")
	}

	// Duplicate username/email and invalid addresses are rejected without sending mail.
	for name, values := range map[string]map[string]string{
		"duplicate_user":  {"username": "mama", "email": "other@example.com"},
		"duplicate_email": {"username": "papa", "email": "mama@example.com"},
		"invalid_email":   {"username": "papa", "email": "not-an-email"},
		"empty_user":      {"username": "", "email": "papa@example.com"},
	} {
		resp, _ := postFormRequest(t, client, ts.URL+"/settings/admins/invite", csrfForm(values), sessionCookie)
		if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
			t.Fatalf("%s: expected error redirect, got status=%d location=%q", name, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if mailer.count() != 1 {
		t.Fatalf("rejected invitations must not send mail, got %d messages", mailer.count())
	}
	if _, err := store.GetAdminByUsername("papa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected invitation must not create admin, got err=%v", err)
	}

	// The invite link renders a password form; invalid tokens are rejected.
	resp, body = getRequest(t, client, ts.URL+"/invite/"+inviteToken)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "mama@example.com") || !strings.Contains(body, "/invite/"+inviteToken) {
		t.Fatalf("invite GET: status=%d body=%s", resp.StatusCode, body)
	}
	resp, _ = getRequest(t, client, ts.URL+"/invite/not-a-real-token")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid invite token, got %d", resp.StatusCode)
	}

	// Password validation keeps the token usable.
	resp, _ = postFormRequest(t, client, ts.URL+"/invite/"+inviteToken, url.Values{"password": {"short"}, "password_confirm": {"short"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for short invite password, got %d", resp.StatusCode)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/invite/"+inviteToken, url.Values{"password": {"NeuesPasswort1!"}, "password_confirm": {"AnderesPasswort1!"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatching invite password, got %d", resp.StatusCode)
	}
	if _, err := store.GetAdminInvite(inviteToken, now); err != nil {
		t.Fatalf("invite token should still be valid after validation errors: %v", err)
	}

	// Accepting the invitation sets the password and consumes the token once.
	resp, _ = postFormRequest(t, client, ts.URL+"/invite/"+inviteToken, url.Values{"password": {"NeuesPasswort1!"}, "password_confirm": {"NeuesPasswort1!"}})
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "/login?flash=") {
		t.Fatalf("invite redeem: status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	mama, err = store.GetAdminByUsername("mama")
	if err != nil || mama.Pending || !VerifyPassword("NeuesPasswort1!", mama.PasswordHash) {
		t.Fatalf("expected accepted admin with new password, got admin=%+v err=%v", mama, err)
	}
	if _, err := store.GetAdminInvite(inviteToken, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invite token must be consumed, got err=%v", err)
	}
	resp, _ = getRequest(t, client, ts.URL+"/invite/"+inviteToken)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when reusing invite token, got %d", resp.StatusCode)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/invite/"+inviteToken, url.Values{"password": {"NochEinPasswort1!"}, "password_confirm": {"NochEinPasswort1!"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when reusing invite token via POST, got %d", resp.StatusCode)
	}

	// The invited parent can now sign in.
	resp, _ = postFormRequest(t, client, ts.URL+"/login", url.Values{"username": {"mama"}, "password": {"NeuesPasswort1!"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("expected login of invited parent, status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Expired invitation tokens are rejected and cleaned up.
	resp, _ = postFormRequest(t, client, ts.URL+"/settings/admins/invite", csrfForm(map[string]string{
		"username": "oma",
		"email":    "oma@example.com",
	}), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected second invite creation to succeed, got %d", resp.StatusCode)
	}
	expiredToken := extractToken(t, mailer.last(t).Body, "invite")
	if _, err := store.db.Exec(`UPDATE admin_invites SET expires_at = ? WHERE token_hash = ?`,
		now.Add(-time.Minute).Format(time.RFC3339), HashToken(expiredToken)); err != nil {
		t.Fatalf("expire invite token: %v", err)
	}
	resp, _ = getRequest(t, client, ts.URL+"/invite/"+expiredToken)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for expired invite, got %d", resp.StatusCode)
	}
}

func TestInviteRollbackOnMailFailure(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	mailer := &fakeMailer{err: errors.New("smtp unavailable")}
	srv, store := newMailTestServer(t, func() time.Time { return now }, mailer)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := noRedirectClient()

	parent := mustCreateAdmin(t, store, "eltern", "eltern@example.com", "Geheim1234!")
	sessionCookie, sess := mustSession(t, store, parent.ID)
	resp, _ := postFormRequest(t, client, ts.URL+"/settings/admins/invite", url.Values{
		"csrf_token": {sess.CSRFToken},
		"username":   {"mama"},
		"email":      {"mama@example.com"},
	}, sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("expected error redirect on mail failure, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.GetAdminByUsername("mama"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pending admin must be removed when sending fails, got err=%v", err)
	}
}

func TestEmailDisabledWithoutSMTP(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	srv, store := newMailTestServer(t, func() time.Time { return now }, nil)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := noRedirectClient()

	parent := mustCreateAdmin(t, store, "eltern", "", "Geheim1234!")
	sessionCookie, sess := mustSession(t, store, parent.ID)

	_, body := getRequest(t, client, ts.URL+"/login")
	if strings.Contains(body, `/forgot-password`) {
		t.Fatal("forgot-password link must be hidden when SMTP is not configured")
	}
	_, body = getRequest(t, client, ts.URL+"/forgot-password")
	if !strings.Contains(body, "nicht konfiguriert") || strings.Contains(body, `action="/forgot-password"`) {
		t.Fatalf("expected disabled notice instead of form, got: %s", body)
	}
	resp, _ := postFormRequest(t, client, ts.URL+"/forgot-password", url.Values{"email": {"eltern@example.com"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when posting forgot-password without SMTP, got %d", resp.StatusCode)
	}
	_, body = getRequest(t, client, ts.URL+"/settings", sessionCookie)
	if strings.Contains(body, `action="/settings/admins/invite"`) || !strings.Contains(body, "E-Mail-Versand ist nicht konfiguriert") {
		t.Fatalf("expected invite form disabled in settings, got: %s", body)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/settings/admins/invite", url.Values{
		"csrf_token": {sess.CSRFToken},
		"username":   {"mama"},
		"email":      {"mama@example.com"},
	}, sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("expected error redirect when inviting without SMTP, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestPasswordResetFlowAndAntiEnumeration(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	mailer := &fakeMailer{}
	srv, store := newMailTestServer(t, func() time.Time { return now }, mailer)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := noRedirectClient()

	admin := mustCreateAdmin(t, store, "eltern", "eltern@example.com", "Geheim1234!")
	oldSessionCookie, _ := mustSession(t, store, admin.ID)
	_ = oldSessionCookie
	oldSessionRaw := oldSessionCookie.Value
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if err := store.SaveAdminTOTPSecret(admin.ID, secret); err != nil {
		t.Fatalf("SaveAdminTOTPSecret: %v", err)
	}
	if err := store.EnableAdminTOTP(admin.ID); err != nil {
		t.Fatalf("EnableAdminTOTP: %v", err)
	}

	// Existing and unknown addresses produce the same response; only existing ones get mail.
	postForgot := func(email, ip string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest("POST", ts.URL+"/forgot-password", strings.NewReader(url.Values{"email": {email}}.Encode()))
		if err != nil {
			t.Fatalf("NewRequest forgot: %v", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST forgot-password: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(body)
	}
	knownResp, _ := postForgot(" ELTERN@Example.com ", "10.0.0.1")
	unknownResp, _ := postForgot("unbekannt@example.com", "10.0.0.2")
	if knownResp.StatusCode != http.StatusSeeOther || unknownResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 for known/unknown reset requests, got %d/%d", knownResp.StatusCode, unknownResp.StatusCode)
	}
	if knownResp.Header.Get("Location") != unknownResp.Header.Get("Location") || !strings.Contains(knownResp.Header.Get("Location"), "flash=") {
		t.Fatalf("expected identical generic redirect, got known=%q unknown=%q", knownResp.Header.Get("Location"), unknownResp.Header.Get("Location"))
	}
	if mailer.count() != 1 {
		t.Fatalf("expected exactly one reset email, got %d", mailer.count())
	}
	mail := mailer.last(t)
	if mail.To != "eltern@example.com" || !strings.Contains(mail.Body, "1 Stunde") {
		t.Fatalf("unexpected reset email: %+v", mail)
	}
	resetToken := extractToken(t, mail.Body, "reset-password")

	// Invalid email syntax is a direct validation error, not an account lookup.
	invalidResp, _ := postForgot("not-an-email", "10.0.0.3")
	if invalidResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid email syntax, got %d", invalidResp.StatusCode)
	}

	// A second request replaces the first token.
	_, _ = postForgot("eltern@example.com", "10.0.0.4")
	secondToken := extractToken(t, mailer.last(t).Body, "reset-password")
	if _, err := store.GetPasswordReset(resetToken, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("first reset token should be invalidated by a new request, got err=%v", err)
	}
	resetToken = secondToken

	// The reset link renders the password form and validates password input.
	resp, body := getRequest(t, client, ts.URL+"/reset-password/"+resetToken)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "/reset-password/"+resetToken) {
		t.Fatalf("reset GET: status=%d body=%s", resp.StatusCode, body)
	}
	resp, _ = getRequest(t, client, ts.URL+"/reset-password/bogus")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid reset token, got %d", resp.StatusCode)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/reset-password/"+resetToken, url.Values{"password": {"short"}, "password_confirm": {"short"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for short reset password, got %d", resp.StatusCode)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/reset-password/"+resetToken, url.Values{"password": {"ResetPass123!"}, "password_confirm": {"DifferentPass123!"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatching reset password, got %d", resp.StatusCode)
	}

	// Redeeming the token changes the password, invalidates sessions, and preserves 2FA.
	resp, _ = postFormRequest(t, client, ts.URL+"/reset-password/"+resetToken, url.Values{"password": {"ResetPass123!"}, "password_confirm": {"ResetPass123!"}})
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "/login?flash=") {
		t.Fatalf("reset redeem: status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.GetWebSession(oldSessionRaw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reset must invalidate existing sessions, got err=%v", err)
	}
	if _, err := store.GetPasswordReset(resetToken, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reset token must be consumed, got err=%v", err)
	}
	if totp, err := store.GetAdminTOTP(admin.ID); err != nil || !totp.Enabled {
		t.Fatalf("password reset must preserve TOTP, totp=%+v err=%v", totp, err)
	}
	resp, _ = getRequest(t, client, ts.URL+"/reset-password/"+resetToken)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when reusing reset link, got %d", resp.StatusCode)
	}

	// Old password fails; new password passes password check and still reaches 2FA.
	resp, _ = postFormRequest(t, client, ts.URL+"/login", url.Values{"username": {"eltern"}, "password": {"Geheim1234!"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old password should fail after reset, got %d", resp.StatusCode)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/login", url.Values{"username": {"eltern"}, "password": {"ResetPass123!"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login/2fa" {
		t.Fatalf("new password should lead to 2FA challenge, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Requesting a new link after expiry yields an invalid link and changes nothing.
	_, _ = postForgot("eltern@example.com", "10.0.0.5")
	expiredToken := extractToken(t, mailer.last(t).Body, "reset-password")
	if _, err := store.db.Exec(`UPDATE admin_password_resets SET expires_at = ? WHERE token_hash = ?`,
		now.Add(-time.Minute).Format(time.RFC3339), HashToken(expiredToken)); err != nil {
		t.Fatalf("expire reset token: %v", err)
	}
	resp, _ = getRequest(t, client, ts.URL+"/reset-password/"+expiredToken)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for expired reset token, got %d", resp.StatusCode)
	}
	resp, _ = postFormRequest(t, client, ts.URL+"/reset-password/"+expiredToken, url.Values{"password": {"OtherPass123!"}, "password_confirm": {"OtherPass123!"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 redeeming expired reset token, got %d", resp.StatusCode)
	}
}

func TestForgotPasswordRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	mailer := &fakeMailer{}
	srv, store := newMailTestServer(t, func() time.Time { return now }, mailer)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := noRedirectClient()
	mustCreateAdmin(t, store, "eltern", "eltern@example.com", "Geheim1234!")

	postForgot := func() *http.Response {
		t.Helper()
		req, err := http.NewRequest("POST", ts.URL+"/forgot-password", strings.NewReader(url.Values{"email": {"unbekannt@example.com"}}.Encode()))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", "10.1.2.3")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST forgot-password: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}
	for i := 0; i < 5; i++ {
		if resp := postForgot(); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("request %d should be allowed, got %d", i+1, resp.StatusCode)
		}
	}
	resp := postForgot()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 5 forgot-password requests, got %d", resp.StatusCode)
	}
	// A different IP is still allowed.
	req, _ := http.NewRequest("POST", ts.URL+"/forgot-password", strings.NewReader(url.Values{"email": {"unbekannt@example.com"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", "10.1.2.4")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST forgot-password other IP: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("different IP should not be rate limited, got %d", resp.StatusCode)
	}
}

func TestAccountEmailSettings(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	mailer := &fakeMailer{}
	srv, store := newMailTestServer(t, func() time.Time { return now }, mailer)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := noRedirectClient()

	admin := mustCreateAdmin(t, store, "eltern", "", "Geheim1234!")
	mustCreateAdmin(t, store, "mama", "mama@example.com", "NochGeheim1!")
	sessionCookie, sess := mustSession(t, store, admin.ID)
	postEmail := func(email, password string) *http.Response {
		t.Helper()
		resp, _ := postFormRequest(t, client, ts.URL+"/settings/email", url.Values{
			"csrf_token":       {sess.CSRFToken},
			"email":            {email},
			"current_password": {password},
		}, sessionCookie)
		return resp
	}

	resp := postEmail(" Neu@Example.COM ", "Geheim1234!")
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "flash=") {
		t.Fatalf("expected email save flash, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	updated, _ := store.GetAdminByID(admin.ID)
	if updated.Email != "neu@example.com" {
		t.Fatalf("expected normalized email, got %q", updated.Email)
	}
	_, body := getRequest(t, client, ts.URL+"/settings", sessionCookie)
	if !strings.Contains(body, "neu@example.com") || !strings.Contains(body, `action="/settings/email"`) {
		t.Fatalf("expected current email and form in settings, got: %s", body)
	}

	// Wrong password, invalid address and duplicate address are rejected.
	for name, resp := range map[string]*http.Response{
		"wrong_password": postEmail("anders@example.com", "FalschesPasswort1!"),
		"invalid_email":  postEmail("not-an-email", "Geheim1234!"),
		"duplicate":      postEmail("mama@example.com", "Geheim1234!"),
	} {
		if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
			t.Fatalf("%s: expected error redirect, got status=%d location=%q", name, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	updated, _ = store.GetAdminByID(admin.ID)
	if updated.Email != "neu@example.com" {
		t.Fatalf("failed changes must not alter email, got %q", updated.Email)
	}

	// Setup accepts an optional email address.
	srv2, store2 := newMailTestServer(t, func() time.Time { return now }, nil)
	ts2 := httptest.NewServer(srv2)
	defer ts2.Close()
	resp, _ = postFormRequest(t, noRedirectClient(), ts2.URL+"/setup", url.Values{
		"username":         {"erster"},
		"email":            {"Erster@Example.com"},
		"password":         {"Geheim1234!"},
		"password_confirm": {"Geheim1234!"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup with email failed: status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	first, err := store2.GetAdminByUsername("erster")
	if err != nil || first.Email != "erster@example.com" {
		t.Fatalf("expected setup admin with normalized email, got admin=%+v err=%v", first, err)
	}
}

func TestAdminEmailMigrationFromOldSchema(t *testing.T) {
	dbPath := t.TempDir() + "/old.db"
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := db.Exec(`
CREATE TABLE admins (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	created_at TEXT NOT NULL
);
INSERT INTO admins (username, password_hash, created_at) VALUES ('alt', 'hash', '2026-01-01T00:00:00Z');
`); err != nil {
		t.Fatalf("create old schema: %v", err)
	}
	_ = db.Close()

	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore migration: %v", err)
	}
	defer store.Close()
	old, err := store.GetAdminByUsername("alt")
	if err != nil || old.Email != "" || old.Pending {
		t.Fatalf("expected migrated old admin, got admin=%+v err=%v", old, err)
	}
	if err := store.UpdateAdminEmail(old.ID, "alt@example.com"); err != nil {
		t.Fatalf("UpdateAdminEmail after migration: %v", err)
	}
	old, _ = store.GetAdminByID(old.ID)
	if old.Email != "alt@example.com" {
		t.Fatalf("expected updated email after migration, got %q", old.Email)
	}
	if err := store.CreateAdminWithEmail("zweiter", "ALT@example.com", "hash2"); !errors.Is(err, ErrEmailExists) {
		t.Fatalf("expected unique email index after migration, got %v", err)
	}
}

func TestSMTPMailerDeliversMessage(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(conn)
		_, _ = fmt.Fprintf(conn, "220 localhost ESMTP\r\n")
		inData := false
		var data strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					_, _ = fmt.Fprintf(conn, "250 OK\r\n")
					received <- data.String()
					continue
				}
				if strings.HasPrefix(line, "..") {
					line = line[1:]
				}
				data.WriteString(line)
				continue
			}
			upper := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				_, _ = fmt.Fprintf(conn, "250-localhost\r\n250 OK\r\n")
			case strings.HasPrefix(upper, "MAIL FROM"), strings.HasPrefix(upper, "RCPT TO"):
				_, _ = fmt.Fprintf(conn, "250 OK\r\n")
			case upper == "DATA":
				_, _ = fmt.Fprintf(conn, "354 End data with <CR><LF>.<CR><LF>\r\n")
				inData = true
			case upper == "QUIT":
				_, _ = fmt.Fprintf(conn, "221 Bye\r\n")
				return
			default:
				_, _ = fmt.Fprintf(conn, "250 OK\r\n")
			}
		}
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	mailer, err := NewSMTPMailer(SMTPConfig{
		Host:    "127.0.0.1",
		Port:    port,
		From:    "ScreenTime <noreply@example.com>",
		TLS:     "none",
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSMTPMailer: %v", err)
	}
	err = mailer.Send(context.Background(), MailMessage{
		To:      "User@Example.com",
		Subject: "Einladung für mama",
		Body:    "Hallo\n\nLink: https://screentime.test/invite/abc\n",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	var message string
	select {
	case message = <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SMTP message")
	}
	for _, want := range []string{
		"From: ",
		"<noreply@example.com>",
		"To: user@example.com\r\n",
		"Subject: ",
		"Content-Type: text/plain; charset=UTF-8\r\n",
		"Link: https://screentime.test/invite/abc\r\n",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("SMTP message missing %q:\n%s", want, message)
		}
	}
	if strings.Contains(message, "\n\n") && !strings.Contains(message, "\r\n\r\n") {
		t.Fatalf("message body must use CRLF line endings:\n%s", message)
	}

	if err := mailer.Send(context.Background(), MailMessage{To: "user@example.com", Subject: "Bad\r\nBcc: x@y.de", Body: "x"}); err == nil {
		t.Fatal("expected header injection subject to be rejected")
	}
	if err := mailer.Send(context.Background(), MailMessage{To: "not-an-email", Subject: "x", Body: "x"}); err == nil {
		t.Fatal("expected invalid recipient to be rejected")
	}
}

func TestEmailTemplateLinkAndBodyFormatting(t *testing.T) {
	mailer := &fakeMailer{}
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	srv, _ := newMailTestServer(t, func() time.Time { return now }, mailer)
	admin := &Admin{ID: 1, Username: "mama", Email: "mama@example.com"}
	if err := srv.sendInviteEmail(context.Background(), "en", admin, "tok123"); err != nil {
		t.Fatalf("sendInviteEmail: %v", err)
	}
	msg := mailer.last(t)
	if !strings.Contains(msg.Body, "https://screentime.test/invite/tok123") || !strings.Contains(msg.Body, "7 days") {
		t.Fatalf("unexpected English invite body: %s", msg.Body)
	}
	if err := srv.sendPasswordResetEmail(context.Background(), "en", admin, "reset456"); err != nil {
		t.Fatalf("sendPasswordResetEmail: %v", err)
	}
	msg = mailer.last(t)
	if !strings.Contains(msg.Body, "https://screentime.test/reset-password/reset456") || !strings.Contains(msg.Body, "1 hour") {
		t.Fatalf("unexpected English reset body: %s", msg.Body)
	}
	// Ensure the rendered message builder contains no bare LF line endings.
	raw := buildEmailMessage("ScreenTime <noreply@example.com>", "mama@example.com", msg.Subject, msg.Body)
	if bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte("\n")) {
		t.Fatalf("message contains bare LF: %q", raw)
	}
}
