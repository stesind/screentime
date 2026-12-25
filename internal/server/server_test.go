package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

func newTestServer(t *testing.T, fixedNow time.Time) (*Server, *Store) {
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
	srv, err := New(store, Config{
		Location:     loc,
		TrustProxy:   true,
		Logger:       log.New(io.Discard, "", 0),
		SSEKeepalive: 500 * time.Millisecond,
		Now:          func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	return srv, store
}

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("super-secret-123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword("super-secret-123", hash) {
		t.Fatal("expected valid password to verify")
	}
	if VerifyPassword("wrong-password", hash) {
		t.Fatal("expected wrong password to fail verification")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected error for short password")
	}
}

func TestLoginRateLimiter(t *testing.T) {
	lim := NewLoginRateLimiter(3, time.Minute)
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		if ok, _ := lim.Allow("1.2.3.4", now); !ok {
			t.Fatalf("attempt %d should be allowed before block", i)
		}
		lim.RecordFailure("1.2.3.4", now)
	}
	if ok, wait := lim.Allow("1.2.3.4", now.Add(10*time.Second)); ok || wait <= 0 {
		t.Fatalf("expected IP to be blocked after 3 failures, got ok=%v wait=%v", ok, wait)
	}
	if ok, _ := lim.Allow("1.2.3.4", now.Add(61*time.Second)); !ok {
		t.Fatal("expected IP to be allowed after backoff window")
	}
	lim.Reset("1.2.3.4")
	if ok, _ := lim.Allow("1.2.3.4", now); !ok {
		t.Fatal("expected reset to clear block")
	}
}

func TestWebAuthSetupCSRFAndPWA(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	srv, _ := newTestServer(t, now)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Unauthenticated GET / redirects to /setup when no admin exists.
	noRedirect := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := noRedirect.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup" {
		t.Fatalf("expected redirect to /setup, got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Setup creates initial admin and returns session cookie.
	form := url.Values{
		"username":         {"eltern"},
		"password":         {"Geheim1234!"},
		"password_confirm": {"Geheim1234!"},
	}
	resp, err = noRedirect.PostForm(ts.URL+"/setup", form)
	if err != nil {
		t.Fatalf("POST /setup: %v", err)
	}
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 after setup, got %d", resp.StatusCode)
	}
	var sessCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatal("expected session cookie after setup")
	}

	// Second setup attempt must be rejected.
	resp, err = noRedirect.PostForm(ts.URL+"/setup", form)
	if err != nil {
		t.Fatalf("second POST /setup: %v", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on second setup, got %d", resp.StatusCode)
	}

	// Fetch dashboard with session cookie and extract CSRF token.
	req, _ := http.NewRequest("GET", ts.URL+"/", nil)
	req.AddCookie(sessCookie)
	resp, err = noRedirect.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / authenticated failed: err=%v status=%v", err, resp.StatusCode)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	re := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)
	matches := re.FindSubmatch(bodyBytes)
	if len(matches) < 2 {
		t.Fatal("could not find csrf_token in dashboard HTML")
	}
	csrf := string(matches[1])

	// POST without CSRF must fail with 403.
	badReq, _ := http.NewRequest("POST", ts.URL+"/clients/new", strings.NewReader("name=PC1"))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badReq.AddCookie(sessCookie)
	resp, err = noRedirect.Do(badReq)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got err=%v status=%d", err, resp.StatusCode)
	}

	// POST with valid CSRF succeeds.
	goodForm := url.Values{"csrf_token": {csrf}, "name": {"Kinder-PC"}}
	goodReq, _ := http.NewRequest("POST", ts.URL+"/clients/new", strings.NewReader(goodForm.Encode()))
	goodReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	goodReq.AddCookie(sessCookie)
	resp, err = noRedirect.Do(goodReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 creating client with valid CSRF, got err=%v status=%d", err, resp.StatusCode)
	}

	// PWA, help & legal endpoints
	for _, path := range []string{"/manifest.json", "/sw.js", "/static/icon.svg", "/static/icon-192.png", "/healthz", "/help", "/legal"} {
		r, err := http.Get(ts.URL + path)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: err=%v status=%v", path, err, r.StatusCode)
		}
		r.Body.Close()
	}
}

func TestClientProtocolMultiPCAndSSE(t *testing.T) {
	// 2026-12-21T16:00:00+01:00
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, loc)
	srv, store := newTestServer(t, now)

	if _, err := store.SaveProfile(Profile{
		ID:             "lisa",
		Name:           "Lisa",
		GraceMinutes:   2,
		DailyLimitsMin: map[string]int{"mon": 60},
		Windows:        map[string][][2]string{"mon": {{"15:00", "19:30"}}},
	}, true); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	c1, tok1, err := store.CreateClient("CachyOS-PC")
	if err != nil {
		t.Fatalf("CreateClient 1: %v", err)
	}
	c2, tok2, err := store.CreateClient("Ubuntu-Laptop")
	if err != nil {
		t.Fatalf("CreateClient 2: %v", err)
	}
	if _, err := store.UpsertClientMapping(c1.ID, "lisa", "lisa"); err != nil {
		t.Fatalf("map c1: %v", err)
	}
	if _, err := store.UpsertClientMapping(c2.ID, "lisa_nb", "lisa"); err != nil {
		t.Fatalf("map c2: %v", err)
	}

	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Unauthorized request rejected.
	resp, err := http.Get(ts.URL + "/api/v1/client/policy")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got err=%v status=%d", err, resp.StatusCode)
	}

	// Client 1 reports 900s usage via heartbeat.
	hbBody, _ := json.Marshal(protocol.HeartbeatRequest{
		Date:        "2026-12-21",
		UsageSec:    map[string]int{"lisa": 900},
		ActiveUsers: []string{"lisa"},
	})
	hbReq, _ := http.NewRequest("POST", ts.URL+"/api/v1/client/heartbeat", bytes.NewReader(hbBody))
	hbReq.Header.Set("Authorization", "Bearer "+tok1)
	hbResp, err := http.DefaultClient.Do(hbReq)
	if err != nil || hbResp.StatusCode != http.StatusOK {
		t.Fatalf("client1 heartbeat failed: err=%v status=%v", err, hbResp.StatusCode)
	}
	hbResp.Body.Close()

	// Client 2 fetches policy and must see used_elsewhere_sec = 900 for lisa_nb.
	polReq, _ := http.NewRequest("GET", ts.URL+"/api/v1/client/policy", nil)
	polReq.Header.Set("Authorization", "Bearer "+tok2)
	polResp, err := http.DefaultClient.Do(polReq)
	if err != nil || polResp.StatusCode != http.StatusOK {
		t.Fatalf("client2 policy failed: err=%v status=%v", err, polResp.StatusCode)
	}
	var pol protocol.PolicyResponse
	if err := json.NewDecoder(polResp.Body).Decode(&pol); err != nil {
		t.Fatalf("decode policy: %v", err)
	}
	polResp.Body.Close()

	up, ok := pol.Users["lisa_nb"]
	if !ok {
		t.Fatalf("expected lisa_nb in policy users, got %+v", pol.Users)
	}
	if up.UsedElsewhereSec != 900 {
		t.Fatalf("expected used_elsewhere_sec=900, got %d", up.UsedElsewhereSec)
	}

	// Connect SSE stream for Client 1 and verify instant policy_changed push on bonus.
	sseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, "GET", ts.URL+"/api/v1/client/events", nil)
	sseReq.Header.Set("Authorization", "Bearer "+tok1)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE connect failed: err=%v status=%v", err, sseResp.StatusCode)
	}
	defer sseResp.Body.Close()

	scanner := bufio.NewScanner(sseResp.Body)
	// Read initial ": connected" line.
	if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), ": connected") {
		t.Fatalf("expected initial SSE comment, got %q (err=%v)", scanner.Text(), scanner.Err())
	}

	// Trigger bonus adjustment and broadcast.
	_, ver, err := store.AdjustBonus("lisa", "2026-12-21", 30)
	if err != nil {
		t.Fatalf("AdjustBonus: %v", err)
	}
	srv.broker.NotifyPolicyChanged(ver)

	foundEvent := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: policy_changed") {
			foundEvent = true
			break
		}
	}
	if !foundEvent {
		t.Fatalf("did not receive policy_changed SSE event (err=%v)", scanner.Err())
	}
}

func TestAdminRESTAPIForHomeAssistant(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, loc)
	srv, store := newTestServer(t, now)

	if _, err := store.SaveProfile(Profile{
		ID:             "lisa",
		Name:           "Lisa",
		GraceMinutes:   2,
		DailyLimitsMin: map[string]int{"mon": 60},
		Windows:        map[string][][2]string{"mon": {{"15:00", "19:30"}}},
	}, true); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	_, clientToken, err := store.CreateClient("Kinder-PC")
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	apiTok, rawAPIToken, err := store.CreateAPIToken("Home Assistant")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}

	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Strict token scope separation:
	// 1. Client PC token must NOT access /api/v1/admin/*
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/admin/profiles", nil)
	req.Header.Set("Authorization", "Bearer "+clientToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when client token calls admin API, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Admin API token must NOT access /api/v1/client/*
	req, _ = http.NewRequest("GET", ts.URL+"/api/v1/client/policy", nil)
	req.Header.Set("Authorization", "Bearer "+rawAPIToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when admin API token calls client API, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 3. GET /api/v1/admin/profiles succeeds and keys profiles by ID.
	req, _ = http.NewRequest("GET", ts.URL+"/api/v1/admin/profiles", nil)
	req.Header.Set("Authorization", "Bearer "+rawAPIToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/profiles failed: err=%v status=%v", err, resp.StatusCode)
	}
	var listResp AdminProfilesResponse
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode profiles list: %v", err)
	}
	resp.Body.Close()
	lisa, ok := listResp.Profiles["lisa"]
	if !ok || !lisa.Allowed || lisa.RemainingMin != 60 {
		t.Fatalf("unexpected lisa status: %+v", lisa)
	}
	if len(lisa.History7d) != 7 {
		t.Fatalf("expected 7 days in history_7d, got %d", len(lisa.History7d))
	}
	if lisa.History7d[6].Date != "2026-12-21" {
		t.Fatalf("expected last history_7d entry to be today 2026-12-21, got %q", lisa.History7d[6].Date)
	}

	// 4. Relative bonus (+15m) -> 75m remaining.
	req, _ = http.NewRequest("POST", ts.URL+"/api/v1/admin/profiles/lisa/bonus", strings.NewReader(`{"delta_min":15}`))
	req.Header.Set("Authorization", "Bearer "+rawAPIToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST bonus delta_min failed: err=%v status=%v", err, resp.StatusCode)
	}
	var st AdminProfileStatus
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if st.BonusMinToday != 15 || st.RemainingMin != 75 {
		t.Fatalf("expected bonus=15 remaining=75, got %+v", st)
	}

	// 5. Idempotent set_min (-20m, e.g. Family Link sync) -> 40m remaining, even if called twice!
	for i := 0; i < 2; i++ {
		req, _ = http.NewRequest("POST", ts.URL+"/api/v1/admin/profiles/lisa/bonus", strings.NewReader(`{"set_min":-20}`))
		req.Header.Set("Authorization", "Bearer "+rawAPIToken)
		resp, err = http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("POST bonus set_min #%d failed: err=%v status=%v", i, err, resp.StatusCode)
		}
		_ = json.NewDecoder(resp.Body).Decode(&st)
		resp.Body.Close()
		if st.BonusMinToday != -20 || st.RemainingMin != 40 {
			t.Fatalf("expected idempotent bonus=-20 remaining=40, got %+v", st)
		}
	}

	// 6. Lock & Unlock
	req, _ = http.NewRequest("POST", ts.URL+"/api/v1/admin/profiles/lisa/lock", strings.NewReader(`{"minutes":30}`))
	req.Header.Set("Authorization", "Bearer "+rawAPIToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST lock failed: err=%v status=%v", err, resp.StatusCode)
	}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if st.Allowed || !st.ManuallyLocked || st.Status != "locked" {
		t.Fatalf("expected locked profile, got %+v", st)
	}

	req, _ = http.NewRequest("POST", ts.URL+"/api/v1/admin/profiles/lisa/unlock", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+rawAPIToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST unlock failed: err=%v status=%v", err, resp.StatusCode)
	}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if !st.Allowed || st.ManuallyLocked {
		t.Fatalf("expected unlocked profile, got %+v", st)
	}

	// 7. Revoking API token immediately invalidates it.
	if err := store.DeleteAPIToken(apiTok.ID); err != nil {
		t.Fatalf("DeleteAPIToken: %v", err)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/v1/admin/profiles", nil)
	req.Header.Set("Authorization", "Bearer "+rawAPIToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revoking API token, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()
}

func TestParentAccountManagement(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	srv, store := newTestServer(t, now)

	hash, err := HashPassword("Geheim1234!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := store.CreateAdmin("eltern", hash); err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	parent, err := store.GetAdminByUsername("eltern")
	if err != nil {
		t.Fatalf("GetAdminByUsername: %v", err)
	}
	rawSess, sess, err := store.CreateWebSession(parent.ID)
	if err != nil {
		t.Fatalf("CreateWebSession: %v", err)
	}

	ts := httptest.NewServer(srv)
	defer ts.Close()
	noRedirect := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	postForm := func(path string, form url.Values, cookie *http.Cookie) *http.Response {
		t.Helper()
		req, err := http.NewRequest("POST", ts.URL+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatalf("NewRequest %s: %v", path, err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		resp.Body.Close()
		return resp
	}
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: rawSess}
	adminForm := func(username, password, confirm string) url.Values {
		return url.Values{
			"csrf_token":       {sess.CSRFToken},
			"username":         {username},
			"password":         {password},
			"password_confirm": {confirm},
		}
	}

	// Create a second parent account.
	resp := postForm("/settings/admins/new", adminForm("mama", "NochGeheim1!", "NochGeheim1!"), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "flash=") {
		t.Fatalf("expected redirect with flash after creating admin, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	second, err := store.GetAdminByUsername("mama")
	if err != nil {
		t.Fatalf("expected second admin to exist: %v", err)
	}
	if !VerifyPassword("NochGeheim1!", second.PasswordHash) {
		t.Fatal("second admin password hash does not verify")
	}

	// The new parent account can log in.
	loginResp := postForm("/login", url.Values{"username": {"mama"}, "password": {"NochGeheim1!"}}, nil)
	if loginResp.StatusCode != http.StatusSeeOther || loginResp.Header.Get("Location") != "/" {
		t.Fatalf("expected login redirect for new parent, got status=%d location=%q", loginResp.StatusCode, loginResp.Header.Get("Location"))
	}
	foundSecondSession := false
	for _, c := range loginResp.Cookies() {
		if c.Name == sessionCookieName && c.Value != "" {
			foundSecondSession = true
		}
	}
	if !foundSecondSession {
		t.Fatal("expected session cookie after logging in as second parent")
	}

	// Duplicate usernames, empty usernames, short and mismatching passwords are rejected.
	for name, form := range map[string]url.Values{
		"duplicate": adminForm("mama", "AnderesPass1!", "AnderesPass1!"),
		"empty":     adminForm("", "AnderesPass1!", "AnderesPass1!"),
		"short":     adminForm("papa", "kurz", "kurz"),
		"mismatch":  adminForm("papa", "AnderesPass1!", "AnderesPass2!"),
	} {
		resp := postForm("/settings/admins/new", form, sessionCookie)
		if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
			t.Fatalf("%s: expected error redirect, got status=%d location=%q", name, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if _, err := store.GetAdminByUsername("papa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected invalid account not to be created, got err=%v", err)
	}

	// Settings page lists both accounts and only offers deletion for the other account.
	req, _ := http.NewRequest("GET", ts.URL+"/settings", nil)
	req.AddCookie(sessionCookie)
	resp, err = noRedirect.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings failed: err=%v status=%v", err, resp.StatusCode)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(bodyBytes)
	if !strings.Contains(body, "mama") || !strings.Contains(body, "eltern") {
		t.Fatal("expected both parent accounts in settings HTML")
	}
	if !strings.Contains(body, `id="admins"`) {
		t.Fatal("expected parent accounts anchor in settings HTML")
	}
	if strings.Contains(body, `href="/settings#admins"`) {
		t.Fatal("parent accounts should be inside settings, not a separate menu item")
	}
	if !strings.Contains(body, "/settings/admins/"+strconv.FormatInt(second.ID, 10)+"/delete") {
		t.Fatal("expected delete action for second parent account")
	}
	if strings.Contains(body, "/settings/admins/"+strconv.FormatInt(parent.ID, 10)+"/delete") {
		t.Fatal("current account must not have a delete action")
	}

	// The currently signed-in account cannot delete itself.
	resp = postForm("/settings/admins/"+strconv.FormatInt(parent.ID, 10)+"/delete", url.Values{"csrf_token": {sess.CSRFToken}}, sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("expected error redirect when deleting self, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.GetAdminByID(parent.ID); err != nil {
		t.Fatalf("current admin should still exist: %v", err)
	}

	// Unknown account deletion is rejected cleanly.
	resp = postForm("/settings/admins/999999/delete", url.Values{"csrf_token": {sess.CSRFToken}}, sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("expected error redirect for unknown admin, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Deleting another parent account removes the account and its sessions.
	secondSessRaw, _, err := store.CreateWebSession(second.ID)
	if err != nil {
		t.Fatalf("CreateWebSession(second): %v", err)
	}
	resp = postForm("/settings/admins/"+strconv.FormatInt(second.ID, 10)+"/delete", url.Values{"csrf_token": {sess.CSRFToken}}, sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "flash=") {
		t.Fatalf("expected flash redirect when deleting second admin, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.GetAdminByUsername("mama"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected deleted admin to be gone, got err=%v", err)
	}
	if _, err := store.GetWebSession(secondSessRaw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected deleted admin session to be invalid, got err=%v", err)
	}

	// The last remaining admin account cannot be deleted at store level.
	if err := store.DeleteAdmin(parent.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("expected ErrLastAdmin when deleting last admin, got %v", err)
	}
	admins, err := store.ListAdmins()
	if err != nil {
		t.Fatalf("ListAdmins: %v", err)
	}
	if len(admins) != 1 || admins[0].Username != "eltern" {
		t.Fatalf("expected only initial admin to remain, got %+v", admins)
	}
}

func TestTOTPAndTwoFactorLogin(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)

	// TOTP calculation and verification with +/- one time step tolerance.
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	code, err := TOTPCode(secret, now)
	if err != nil || len(code) != 6 {
		t.Fatalf("TOTPCode: code=%q err=%v", code, err)
	}
	if !VerifyTOTP(secret, code, now) {
		t.Fatal("expected current TOTP code to verify")
	}
	if !VerifyTOTP(secret, code, now.Add(30*time.Second)) {
		t.Fatal("expected previous TOTP step to verify")
	}
	if VerifyTOTP(secret, code, now.Add(90*time.Second)) {
		t.Fatal("expected code outside tolerance to fail")
	}
	if VerifyTOTP(secret, "abcdef", now) {
		t.Fatal("expected non-numeric code to fail")
	}

	srv, store := newTestServer(t, now)
	hash, _ := HashPassword("Geheim1234!")
	if err := store.CreateAdmin("eltern", hash); err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	admin, _ := store.GetAdminByUsername("eltern")
	rawSess, sess, err := store.CreateWebSession(admin.ID)
	if err != nil {
		t.Fatalf("CreateWebSession: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	post := func(path string, form url.Values, cookies ...*http.Cookie) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest("POST", ts.URL+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(body)
	}
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: rawSess}
	csrfForm := func(extra map[string]string) url.Values {
		v := url.Values{"csrf_token": {sess.CSRFToken}}
		for k, val := range extra {
			v.Set(k, val)
		}
		return v
	}

	// Start 2FA setup and enable it with a valid TOTP code.
	resp, _ := post("/settings/2fa/setup", csrfForm(nil), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "flash=") {
		t.Fatalf("2FA setup: expected flash redirect, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	totp, err := store.GetAdminTOTP(admin.ID)
	if err != nil || totp == nil || totp.Enabled {
		t.Fatalf("expected pending TOTP secret, got %+v err=%v", totp, err)
	}
	settingsReq, _ := http.NewRequest("GET", ts.URL+"/settings", nil)
	settingsReq.AddCookie(sessionCookie)
	settingsResp, err := noRedirect.Do(settingsReq)
	if err != nil || settingsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings for QR code failed: err=%v status=%v", err, settingsResp.StatusCode)
	}
	settingsBody, _ := io.ReadAll(settingsResp.Body)
	settingsResp.Body.Close()
	if !strings.Contains(string(settingsBody), "data:image/png;base64,") || strings.Contains(string(settingsBody), "ZgotmplZ") {
		t.Fatal("expected embedded QR code data URI in TOTP setup page")
	}
	currentCode, _ := TOTPCode(totp.Secret, now)
	resp, _ = post("/settings/2fa/enable", csrfForm(map[string]string{"code": "000000"}), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("invalid enable code should redirect with error, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, enableBody := post("/settings/2fa/enable", csrfForm(map[string]string{"code": currentCode}), sessionCookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after enabling 2FA, got %d", resp.StatusCode)
	}
	recoveryMatches := regexp.MustCompile(`[0-9A-F]{5}-[0-9A-F]{5}`).FindAllString(enableBody, -1)
	if len(recoveryMatches) != 8 {
		t.Fatalf("expected 8 recovery codes in enable response, got %d", len(recoveryMatches))
	}
	totp, err = store.GetAdminTOTP(admin.ID)
	if err != nil || !totp.Enabled {
		t.Fatalf("expected TOTP enabled after confirmation, got %+v err=%v", totp, err)
	}

	// Password login now redirects to the 2FA challenge and does not create a session yet.
	resp, _ = post("/login", url.Values{"username": {"eltern"}, "password": {"Geheim1234!"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login/2fa" {
		t.Fatalf("expected redirect to /login/2fa, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var pendingCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == twoFactorCookieName {
			pendingCookie = c
		}
		if c.Name == sessionCookieName && c.Value != "" {
			t.Fatal("session cookie must not be issued before 2FA completes")
		}
	}
	if pendingCookie == nil || pendingCookie.Value == "" {
		t.Fatal("expected pending 2FA cookie")
	}
	req, _ := http.NewRequest("GET", ts.URL+"/login/2fa", nil)
	req.AddCookie(pendingCookie)
	resp, err = noRedirect.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /login/2fa failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Wrong 2FA code is rejected; valid TOTP code completes login.
	resp, _ = post("/login/2fa", url.Values{"code": {"000000"}}, pendingCookie)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong TOTP code, got %d", resp.StatusCode)
	}
	resp, _ = post("/login/2fa", url.Values{"code": {currentCode}}, pendingCookie)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("expected successful 2FA login redirect, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	hasSession := false
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName && c.Value != "" {
			hasSession = true
		}
	}
	if !hasSession {
		t.Fatal("expected session cookie after completing 2FA")
	}

	// Recovery code can be used once.
	loginForChallenge := func() *http.Cookie {
		t.Helper()
		r, _ := post("/login", url.Values{"username": {"eltern"}, "password": {"Geheim1234!"}})
		for _, c := range r.Cookies() {
			if c.Name == twoFactorCookieName && c.Value != "" {
				return c
			}
		}
		t.Fatal("expected 2FA challenge cookie")
		return nil
	}
	recoveryChallenge := loginForChallenge()
	resp, _ = post("/login/2fa", url.Values{"code": {recoveryMatches[0]}}, recoveryChallenge)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("expected recovery code login to succeed, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	reuseChallenge := loginForChallenge()
	resp, _ = post("/login/2fa", url.Values{"code": {recoveryMatches[0]}}, reuseChallenge)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected recovery code reuse to fail, got %d", resp.StatusCode)
	}

	// Disabling 2FA requires password and a valid TOTP/recovery code.
	resp, _ = post("/settings/2fa/disable", csrfForm(map[string]string{"current_password": "wrongpass", "code": currentCode}), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("expected error with wrong password, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if totp, _ := store.GetAdminTOTP(admin.ID); totp == nil || !totp.Enabled {
		t.Fatal("2FA should remain enabled after failed disable attempt")
	}
	resp, _ = post("/settings/2fa/disable", csrfForm(map[string]string{"current_password": "Geheim1234!", "code": currentCode}), sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "flash=") {
		t.Fatalf("expected disable flash redirect, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.GetAdminTOTP(admin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected TOTP config removed, got err=%v", err)
	}

	// Without 2FA, password login creates a session directly again.
	resp, _ = post("/login", url.Values{"username": {"eltern"}, "password": {"Geheim1234!"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("expected direct login after disabling 2FA, got status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestI18nCatalogParityAndLanguageSwitch(t *testing.T) {
	// Verify every key in de exists in en and vice versa.
	for k := range translations["de"] {
		if _, ok := translations["en"][k]; !ok {
			t.Errorf("missing English translation for key %q", k)
		}
	}
	for k := range translations["en"] {
		if _, ok := translations["de"][k]; !ok {
			t.Errorf("missing German translation for key %q", k)
		}
	}

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	srv, _ := newTestServer(t, now)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Accept-Language: en renders English legal & setup pages.
	req, _ := http.NewRequest("GET", ts.URL+"/legal", nil)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,de;q=0.5")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /legal (en) failed: err=%v status=%v", err, resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `<html lang="en">`) || !strings.Contains(string(body), "Privacy Notice") {
		t.Fatalf("expected English legal page, got: %s", string(body)[:200])
	}

	// Language switch sets cookie and prevents open redirects.
	noRedirect := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err = noRedirect.Get(ts.URL + "/lang/en?next=https://evil.example/phish")
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /lang/en failed: err=%v status=%v", err, resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Fatalf("expected open redirect sanitized to '/', got %q", loc)
	}
	var langCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == langCookieName {
			langCookie = c
		}
	}
	if langCookie == nil || langCookie.Value != "en" {
		t.Fatalf("expected screentime_lang=en cookie, got %+v", langCookie)
	}

	// Cookie overrides Accept-Language: de.
	req, _ = http.NewRequest("GET", ts.URL+"/setup", nil)
	req.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	req.AddCookie(langCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /setup with en cookie failed: err=%v status=%v", err, resp.StatusCode)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Set up ScreenTime") {
		t.Fatalf("expected English setup page when en cookie is set")
	}
}

func TestWeeklyUsageChartMultiClient(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, loc)
	srv, store := newTestServer(t, now)

	hash, _ := HashPassword("Geheim1234!")
	_ = store.CreateAdmin("admin", hash)
	admin, _ := store.GetAdminByUsername("admin")
	rawSess, _, _ := store.CreateWebSession(admin.ID)

	if _, err := store.SaveProfile(Profile{
		ID:             "tim",
		Name:           "Tim",
		GraceMinutes:   2,
		DailyLimitsMin: map[string]int{"mon": 90},
	}, true); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	c1, _, _ := store.CreateClient("Oben-PC")
	c2, _, _ := store.CreateClient("Laptop")
	_, _ = store.UpsertClientMapping(c1.ID, "tim", "tim")
	_, _ = store.UpsertClientMapping(c2.ID, "tim", "tim")

	// Record usage across 2 different days and 2 different computers.
	_, _ = store.RecordHeartbeat(c1.ID, protocol.HeartbeatRequest{
		Date:     "2026-12-20",
		UsageSec: map[string]int{"tim": 1800}, // 30m yesterday on Oben-PC
	}, loc, now.AddDate(0, 0, -1))
	_, _ = store.RecordHeartbeat(c1.ID, protocol.HeartbeatRequest{
		Date:     "2026-12-21",
		UsageSec: map[string]int{"tim": 2400}, // 40m today on Oben-PC
	}, loc, now)
	_, _ = store.RecordHeartbeat(c2.ID, protocol.HeartbeatRequest{
		Date:     "2026-12-21",
		UsageSec: map[string]int{"tim": 1200}, // 20m today on Laptop
	}, loc, now)

	// Old day outside 7-day window must be excluded.
	_, _ = store.RecordHeartbeat(c1.ID, protocol.HeartbeatRequest{
		Date:     "2026-12-10",
		UsageSec: map[string]int{"tim": 3600},
	}, loc, now.AddDate(0, 0, -11))

	weekly, _, err := store.GetRecentUsageByProfile(loc, now, 7)
	if err != nil {
		t.Fatalf("GetRecentUsageByProfile: %v", err)
	}
	series := weekly["tim"]
	if len(series) != 7 {
		t.Fatalf("expected 7 days, got %d", len(series))
	}
	// Day index 5 = 2026-12-20 (1800s), Day index 6 = 2026-12-21 (3600s across 2 PCs).
	if series[5].TotalSec != 1800 || len(series[5].Clients) != 1 {
		t.Fatalf("unexpected yesterday summary: %+v", series[5])
	}
	if series[6].TotalSec != 3600 || len(series[6].Clients) != 2 {
		t.Fatalf("unexpected today summary: %+v", series[6])
	}

	// Render dashboard and verify chart markup, both PC colors, and legend appear cleanly (no ZgotmplZ!).
	ts := httptest.NewServer(srv)
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: rawSess})
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: err=%v status=%v", err, resp.StatusCode)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	html := string(bodyBytes)
	if strings.Contains(html, "ZgotmplZ") {
		t.Fatal("template escaping bug (ZgotmplZ) in dashboard chart HTML")
	}
	for _, want := range []string{`class="week-chart"`, `class="fl-chart"`, "Oben-PC", "Laptop", "bar-c0", "bar-c1", `data-chart-day="0"`} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected %q in rendered dashboard HTML", want)
		}
	}
	// Yesterday (2026-12-20) must appear BEFORE today (2026-12-21, rightmost column) inside the chart bars.
	barsStart := strings.Index(html, `class="week-bars"`)
	chartHTML := html[barsStart:]
	posToday := strings.Index(chartHTML, "21.12.2026")
	posYesterday := strings.Index(chartHTML, "20.12.2026")
	if posToday < 0 || posYesterday < 0 || posYesterday >= posToday {
		t.Fatalf("expected yesterday (left) before today (right) in week-bars, posYesterday=%d posToday=%d", posYesterday, posToday)
	}
}
