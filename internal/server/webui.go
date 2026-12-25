package server

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"github.com/stesind/screentime/internal/policy"
)

//go:embed web/templates/*.html web/static/*
var webFS embed.FS

func parseTemplates() (map[string]*template.Template, error) {
	pages := []string{
		"setup.html",
		"login.html",
		"login_2fa.html",
		"forgot_password.html",
		"invite.html",
		"reset_password.html",
		"dashboard.html",
		"profile_form.html",
		"clients.html",
		"settings.html",
		"legal.html",
		"help.html",
	}
	out := make(map[string]*template.Template, len(pages))
	for _, p := range pages {
		t, err := template.ParseFS(webFS, "web/templates/layout.html", "web/templates/"+p)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", p, err)
		}
		out[p] = t
	}
	return out, nil
}

func (s *Server) renderPage(w http.ResponseWriter, name string, status int, data any) {
	t, ok := s.templates[name]
	if !ok {
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		s.logger.Printf("render %s error: %v", name, err)
	}
}

func (s *Server) staticFileHandler() http.Handler {
	sub, err := fs.Sub(webFS, "web/static")
	if err != nil {
		panic(err)
	}
	return http.StripPrefix("/static/", http.FileServer(http.FS(sub)))
}

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	b, err := webFS.ReadFile("web/static/manifest.json")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *Server) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := webFS.ReadFile("web/static/sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Service-Worker-Allowed", "/")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *Server) handleLangSwitch(w http.ResponseWriter, r *http.Request) {
	code := normalizeLang(r.PathValue("code"))
	if code == "" {
		code = "de"
	}
	setLangCookie(w, code, isRequestHTTPS(r, s.trustProxy))
	next := safeRedirectTarget(r.URL.Query().Get("next"))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) currentSession(r *http.Request) (*WebSession, string) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return nil, ""
	}
	ws, err := s.store.GetWebSession(c.Value)
	if err != nil {
		return nil, ""
	}
	return ws, c.Value
}

func (s *Server) requireAuth(next func(http.ResponseWriter, *http.Request, *WebSession)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count, err := s.store.AdminCount()
		if err == nil && count == 0 {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		ws, _ := s.currentSession(r)
		if ws == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			if !verifySameOrigin(r) {
				http.Error(w, "Invalid origin (CSRF protection)", http.StatusForbidden)
				return
			}
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Invalid form data", http.StatusBadRequest)
				return
			}
			tok := r.FormValue("csrf_token")
			if !ConstantTimeEqualStrings(tok, ws.CSRFToken) {
				http.Error(w, "Invalid CSRF token. Please reload the page.", http.StatusForbidden)
				return
			}
		}
		next(w, r, ws)
	}
}

type basePageData struct {
	Lang        string
	CurrentPath string
	Title       string
	User        string
	CSRFToken   string
	ActiveNav   string
	Flash       string
	Error       string
}

func (b basePageData) T(key string, args ...any) string {
	return T(b.Lang, key, args...)
}

func newBasePage(r *http.Request, ws *WebSession, title, activeNav, flash, errMsg string) basePageData {
	lang := detectLang(r)
	bp := basePageData{
		Lang:        lang,
		CurrentPath: r.URL.Path,
		Title:       title,
		ActiveNav:   activeNav,
		Flash:       flash,
		Error:       errMsg,
	}
	if ws != nil {
		bp.User = ws.Username
		bp.CSRFToken = ws.CSRFToken
	}
	return bp
}

// --- Setup, Login & Legal ---

func (s *Server) handleLegalGet(w http.ResponseWriter, r *http.Request) {
	ws, _ := s.currentSession(r)
	lang := detectLang(r)
	s.renderPage(w, "legal.html", http.StatusOK, newBasePage(r, ws, T(lang, "legal.title"), "legal", "", ""))
}

func (s *Server) handleHelpGet(w http.ResponseWriter, r *http.Request) {
	ws, _ := s.currentSession(r)
	lang := detectLang(r)
	scheme := "http"
	if isRequestHTTPS(r, s.trustProxy) {
		scheme = "https"
	}
	origin := scheme + "://" + r.Host
	if r.Host == "" {
		origin = "https://screentime.example.com"
	}
	s.renderPage(w, "help.html", http.StatusOK, struct {
		basePageData
		ServerOrigin string
	}{
		basePageData: newBasePage(r, ws, T(lang, "help.title"), "help", "", ""),
		ServerOrigin: origin,
	})
}

func (s *Server) handleSetupGet(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.AdminCount()
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if count > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	lang := detectLang(r)
	s.renderPage(w, "setup.html", http.StatusOK, struct {
		basePageData
		FormUsername string
		FormEmail    string
	}{
		basePageData: newBasePage(r, nil, T(lang, "setup.title"), "", "", ""),
		FormUsername: "admin",
	})
}

func (s *Server) handleSetupPost(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return
	}
	count, err := s.store.AdminCount()
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if count > 0 {
		http.Error(w, "Setup already completed", http.StatusForbidden)
		return
	}

	lang := detectLang(r)
	_ = r.ParseForm()
	username := strings.TrimSpace(r.FormValue("username"))
	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	confirm := r.FormValue("password_confirm")

	renderErr := func(msg string) {
		s.renderPage(w, "setup.html", http.StatusBadRequest, struct {
			basePageData
			FormUsername string
			FormEmail    string
		}{
			basePageData: newBasePage(r, nil, T(lang, "setup.title"), "", "", msg),
			FormUsername: username,
			FormEmail:    email,
		})
	}

	if username == "" {
		renderErr(T(lang, "setup.err_user"))
		return
	}
	if email != "" {
		if _, err := NormalizeEmail(email); err != nil {
			renderErr(T(lang, "setup.err_email"))
			return
		}
	}
	if len(password) < 8 {
		renderErr(T(lang, "setup.err_pass_len"))
		return
	}
	if password != confirm {
		renderErr(T(lang, "setup.err_pass_match"))
		return
	}

	hash, err := HashPassword(password)
	if err != nil {
		renderErr(T(lang, "setup.err_pass_len"))
		return
	}
	if err := s.store.CreateAdminWithEmail(username, email, hash); err != nil {
		renderErr(T(lang, "setup.err_create"))
		return
	}

	admin, err := s.store.GetAdminByUsername(username)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	rawTok, sess, err := s.store.CreateWebSession(admin.ID)
	if err == nil {
		setSessionCookie(w, rawTok, isRequestHTTPS(r, s.trustProxy), sess.ExpiresAt)
	}
	http.Redirect(w, r, "/?flash="+url.QueryEscape(T(lang, "setup.flash_created")), http.StatusSeeOther)
}

func (s *Server) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.AdminCount()
	if err == nil && count == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if ws, _ := s.currentSession(r); ws != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	lang := detectLang(r)
	s.renderPage(w, "login.html", http.StatusOK, struct {
		basePageData
		FormUsername string
		EmailEnabled bool
	}{
		basePageData: newBasePage(r, nil, T(lang, "login.title"), "", r.URL.Query().Get("flash"), ""),
		EmailEnabled: s.mailer != nil,
	})
}

func (s *Server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return
	}
	lang := detectLang(r)
	ip := clientIP(r, s.trustProxy)
	now := s.now()
	if allowed, wait := s.limiter.Allow(ip, now); !allowed {
		s.renderPage(w, "login.html", http.StatusTooManyRequests, struct {
			basePageData
			FormUsername string
			EmailEnabled bool
		}{
			basePageData: newBasePage(r, nil, T(lang, "login.title"), "", "", T(lang, "login.err_ratelimit", formatRetryAfterLocalized(lang, wait))),
			EmailEnabled: s.mailer != nil,
		})
		return
	}

	_ = r.ParseForm()
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")

	admin, err := s.store.GetAdminByUsername(username)
	if err != nil || !VerifyPassword(password, admin.PasswordHash) {
		s.limiter.RecordFailure(ip, now)
		s.renderPage(w, "login.html", http.StatusUnauthorized, struct {
			basePageData
			FormUsername string
			EmailEnabled bool
		}{
			basePageData: newBasePage(r, nil, T(lang, "login.title"), "", "", T(lang, "login.err_invalid")),
			FormUsername: username,
			EmailEnabled: s.mailer != nil,
		})
		return
	}

	if totp, err := s.store.GetAdminTOTP(admin.ID); err == nil && totp.Enabled {
		rawChallenge, expires, err := s.store.CreateLoginChallenge(admin.ID)
		if err != nil {
			http.Error(w, "Could not create login challenge", http.StatusInternalServerError)
			return
		}
		setTwoFactorCookie(w, rawChallenge, isRequestHTTPS(r, s.trustProxy), expires)
		http.Redirect(w, r, "/login/2fa", http.StatusSeeOther)
		return
	}

	s.limiter.Reset(ip)
	s.store.CleanupExpiredSessions()
	rawTok, sess, err := s.store.CreateWebSession(admin.ID)
	if err != nil {
		http.Error(w, "Could not create session", http.StatusInternalServerError)
		return
	}
	setSessionCookie(w, rawTok, isRequestHTTPS(r, s.trustProxy), sess.ExpiresAt)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogin2FAGet(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.AdminCount()
	if err == nil && count == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if ws, _ := s.currentSession(r); ws != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	lang := detectLang(r)
	c, err := r.Cookie(twoFactorCookieName)
	if err != nil || c.Value == "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if _, err := s.store.GetLoginChallenge(c.Value); err != nil {
		clearTwoFactorCookie(w, isRequestHTTPS(r, s.trustProxy))
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderPage(w, "login_2fa.html", http.StatusOK, newBasePage(r, nil, T(lang, "login2fa.title"), "", "", ""))
}

func (s *Server) handleLogin2FAPost(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		http.Error(w, "Invalid origin (CSRF protection)", http.StatusForbidden)
		return
	}
	lang := detectLang(r)
	ip := clientIP(r, s.trustProxy)
	now := s.now()
	if allowed, wait := s.limiter.Allow(ip, now); !allowed {
		s.renderPage(w, "login_2fa.html", http.StatusTooManyRequests,
			newBasePage(r, nil, T(lang, "login2fa.title"), "", "", T(lang, "login.err_ratelimit", formatRetryAfterLocalized(lang, wait))))
		return
	}
	c, err := r.Cookie(twoFactorCookieName)
	if err != nil || c.Value == "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	admin, err := s.store.GetLoginChallenge(c.Value)
	if err != nil {
		clearTwoFactorCookie(w, isRequestHTTPS(r, s.trustProxy))
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	code := strings.TrimSpace(r.FormValue("code"))
	ok := false
	if totp, err := s.store.GetAdminTOTP(admin.ID); err == nil && totp.Enabled {
		if VerifyTOTP(totp.Secret, code, now) {
			ok = true
		} else if normalized := NormalizeRecoveryCode(code); normalized != "" {
			used, err := s.store.ConsumeAdminRecoveryCode(admin.ID, HashToken(normalized))
			if err == nil && used {
				ok = true
			}
		}
	}
	if !ok {
		s.limiter.RecordFailure(ip, now)
		s.renderPage(w, "login_2fa.html", http.StatusUnauthorized,
			newBasePage(r, nil, T(lang, "login2fa.title"), "", "", T(lang, "login2fa.err_invalid")))
		return
	}

	_ = s.store.DeleteLoginChallenge(c.Value)
	clearTwoFactorCookie(w, isRequestHTTPS(r, s.trustProxy))
	s.limiter.Reset(ip)
	s.store.CleanupExpiredSessions()
	rawTok, sess, err := s.store.CreateWebSession(admin.ID)
	if err != nil {
		http.Error(w, "Could not create session", http.StatusInternalServerError)
		return
	}
	setSessionCookie(w, rawTok, isRequestHTTPS(r, s.trustProxy), sess.ExpiresAt)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- Forgot password, invitations & password reset ---

func (s *Server) renderForgotPasswordPage(w http.ResponseWriter, r *http.Request, status int, flash, errMsg, email string) {
	lang := detectLang(r)
	s.renderPage(w, "forgot_password.html", status, struct {
		basePageData
		FormEmail    string
		EmailEnabled bool
	}{
		basePageData: newBasePage(r, nil, T(lang, "forgot.title"), "", flash, errMsg),
		FormEmail:    email,
		EmailEnabled: s.mailer != nil,
	})
}

func (s *Server) handleForgotPasswordGet(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.AdminCount()
	if err == nil && count == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if ws, _ := s.currentSession(r); ws != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderForgotPasswordPage(w, r, http.StatusOK, r.URL.Query().Get("flash"), "", "")
}

func (s *Server) handleForgotPasswordPost(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return
	}
	count, err := s.store.AdminCount()
	if err == nil && count == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	lang := detectLang(r)
	_ = r.ParseForm()
	emailInput := strings.TrimSpace(r.FormValue("email"))
	if s.mailer == nil {
		s.renderForgotPasswordPage(w, r, http.StatusBadRequest, "", "", emailInput)
		return
	}
	ip := clientIP(r, s.trustProxy)
	now := s.now()
	if allowed, wait := s.resetLimiter.Allow(ip, now); !allowed {
		s.renderForgotPasswordPage(w, r, http.StatusTooManyRequests, "", T(lang, "forgot.err_ratelimit", formatRetryAfterLocalized(lang, wait)), emailInput)
		return
	}
	s.resetLimiter.RecordFailure(ip, now)

	email, err := NormalizeEmail(emailInput)
	if err != nil {
		s.renderForgotPasswordPage(w, r, http.StatusBadRequest, "", T(lang, "forgot.err_invalid"), emailInput)
		return
	}
	if admin, err := s.store.GetAdminByEmail(email); err == nil {
		raw, err := s.store.CreatePasswordReset(admin.ID, now)
		if err != nil {
			s.logger.Printf("password reset token creation failed for admin id %d: %v", admin.ID, err)
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			if err := s.sendPasswordResetEmail(ctx, lang, admin, raw); err != nil {
				s.logger.Printf("password reset email delivery failed: %v", err)
			}
			cancel()
		}
	}
	http.Redirect(w, r, "/forgot-password?flash="+url.QueryEscape(T(lang, "forgot.flash_sent")), http.StatusSeeOther)
}

func (s *Server) renderInvitePage(w http.ResponseWriter, r *http.Request, status int, raw string, admin *Admin, errMsg string) {
	lang := detectLang(r)
	action := ""
	invitedUser := ""
	invitedEmail := ""
	if admin != nil && raw != "" {
		action = "/invite/" + url.PathEscape(raw)
		invitedUser = admin.Username
		invitedEmail = admin.Email
	}
	s.renderPage(w, "invite.html", status, struct {
		basePageData
		Valid        bool
		Action       string
		InvitedUser  string
		InvitedEmail string
	}{
		basePageData: newBasePage(r, nil, T(lang, "invite.title"), "", "", errMsg),
		Valid:        admin != nil,
		Action:       action,
		InvitedUser:  invitedUser,
		InvitedEmail: invitedEmail,
	})
}

func (s *Server) handleInviteGet(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("token")
	admin, err := s.store.GetAdminInvite(raw, s.now())
	if err != nil {
		s.renderInvitePage(w, r, http.StatusBadRequest, "", nil, T(detectLang(r), "invite.err_invalid"))
		return
	}
	s.renderInvitePage(w, r, http.StatusOK, raw, admin, "")
}

func (s *Server) handleInvitePost(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return
	}
	lang := detectLang(r)
	raw := r.PathValue("token")
	admin, err := s.store.GetAdminInvite(raw, s.now())
	if err != nil {
		s.renderInvitePage(w, r, http.StatusBadRequest, "", nil, T(lang, "invite.err_invalid"))
		return
	}
	_ = r.ParseForm()
	password := r.FormValue("password")
	confirm := r.FormValue("password_confirm")
	if len(password) < 8 {
		s.renderInvitePage(w, r, http.StatusBadRequest, raw, admin, T(lang, "invite.err_pass_len"))
		return
	}
	if password != confirm {
		s.renderInvitePage(w, r, http.StatusBadRequest, raw, admin, T(lang, "invite.err_pass_match"))
		return
	}
	hash, err := HashPassword(password)
	if err != nil {
		s.renderInvitePage(w, r, http.StatusBadRequest, raw, admin, T(lang, "invite.err_pass_len"))
		return
	}
	if _, err := s.store.RedeemAdminInvite(raw, hash, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			s.renderInvitePage(w, r, http.StatusBadRequest, "", nil, T(lang, "invite.err_invalid"))
			return
		}
		s.renderInvitePage(w, r, http.StatusInternalServerError, raw, admin, T(lang, "invite.err_save"))
		return
	}
	http.Redirect(w, r, "/login?flash="+url.QueryEscape(T(lang, "invite.flash_done")), http.StatusSeeOther)
}

func (s *Server) renderResetPasswordPage(w http.ResponseWriter, r *http.Request, status int, raw string, valid bool, errMsg string) {
	lang := detectLang(r)
	action := ""
	if valid && raw != "" {
		action = "/reset-password/" + url.PathEscape(raw)
	}
	s.renderPage(w, "reset_password.html", status, struct {
		basePageData
		Valid  bool
		Action string
	}{
		basePageData: newBasePage(r, nil, T(lang, "reset.title"), "", "", errMsg),
		Valid:        valid,
		Action:       action,
	})
}

func (s *Server) handleResetPasswordGet(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("token")
	if _, err := s.store.GetPasswordReset(raw, s.now()); err != nil {
		s.renderResetPasswordPage(w, r, http.StatusBadRequest, "", false, T(detectLang(r), "reset.err_invalid"))
		return
	}
	s.renderResetPasswordPage(w, r, http.StatusOK, raw, true, "")
}

func (s *Server) handleResetPasswordPost(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return
	}
	lang := detectLang(r)
	raw := r.PathValue("token")
	if _, err := s.store.GetPasswordReset(raw, s.now()); err != nil {
		s.renderResetPasswordPage(w, r, http.StatusBadRequest, "", false, T(lang, "reset.err_invalid"))
		return
	}
	_ = r.ParseForm()
	password := r.FormValue("password")
	confirm := r.FormValue("password_confirm")
	if len(password) < 8 {
		s.renderResetPasswordPage(w, r, http.StatusBadRequest, raw, true, T(lang, "reset.err_pass_len"))
		return
	}
	if password != confirm {
		s.renderResetPasswordPage(w, r, http.StatusBadRequest, raw, true, T(lang, "reset.err_pass_match"))
		return
	}
	hash, err := HashPassword(password)
	if err != nil {
		s.renderResetPasswordPage(w, r, http.StatusBadRequest, raw, true, T(lang, "reset.err_pass_len"))
		return
	}
	if _, err := s.store.RedeemPasswordReset(raw, hash, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			s.renderResetPasswordPage(w, r, http.StatusBadRequest, "", false, T(lang, "reset.err_invalid"))
			return
		}
		s.renderResetPasswordPage(w, r, http.StatusInternalServerError, raw, true, T(lang, "reset.err_save"))
		return
	}
	http.Redirect(w, r, "/login?flash="+url.QueryEscape(T(lang, "reset.flash_done")), http.StatusSeeOther)
}

func (s *Server) handleLogoutPost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	_, raw := s.currentSession(r)
	_ = s.store.DeleteWebSession(raw)
	clearSessionCookie(w, isRequestHTTPS(r, s.trustProxy))
	http.Redirect(w, r, "/login?flash="+url.QueryEscape(T(lang, "login.flash_loggedout")), http.StatusSeeOther)
}

// --- Dashboard ---

type chipView struct {
	Label  string
	Online bool
}

type chartSegmentView struct {
	ClientName string
	ColorClass string
	HeightPct  int
	Tooltip    string
	Duration   string
}

type chartDayView struct {
	DayLabel       string
	DateLabel      string
	TotalShort     string
	TotalLong      string
	IsToday        bool
	HasUsage       bool
	Segments       []chartSegmentView
	DetailSummary  string
	DetailSegments []chartSegmentView
}

type chartLegendItem struct {
	ClientName string
	ColorClass string
}

type dashboardCardView struct {
	ID                string
	Name              string
	Subtitle          string
	StatusLabel       string
	BadgeClass        string
	RemainingText     string
	HasDailyLimit     bool
	ProgressPct       int
	ProgressClass     string
	UsedLabel         string
	LimitLabel        string
	BonusText         string
	NoDailyLimitLabel string
	IsManuallyLocked  bool
	Chips             []chipView
	WeekDays          []chartDayView
	WeekHasUsage      bool
	WeekTotalLabel    string
	WeekAvgLabel      string
	WeekYTopLabel     string
	WeekYMidLabel     string
	WeekLimitPct      int
	WeekLimitLabel    string
	WeekLegend        []chartLegendItem
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	now := s.now().In(s.loc)
	states, err := s.store.GetDashboardStates(s.loc, now)
	if err != nil {
		s.logger.Printf("dashboard error: %v", err)
		http.Error(w, "Failed to load dashboard", http.StatusInternalServerError)
		return
	}

	weeklyByProfile, allClients, err := s.store.GetRecentUsageByProfile(s.loc, now, 7)
	if err != nil {
		s.logger.Printf("weekly usage error: %v", err)
		weeklyByProfile = map[string][]DayUsageSummary{}
	}

	// Stable color slot per client computer (0..7) so every PC has the same color across all children.
	clientColorIdx := make(map[string]int, len(allClients))
	for i, c := range allClients {
		clientColorIdx[c.ID] = i % 8
	}

	cards := make([]dashboardCardView, 0, len(states))
	for _, st := range states {
		card := buildDashboardCard(lang, st, now)
		populateWeeklyChart(lang, &card, st, weeklyByProfile[st.Profile.ID], clientColorIdx, now)
		cards = append(cards, card)
	}

	dayLabel := weekdayLabel(lang, policy.WeekdayKey(now.Weekday()))
	s.renderPage(w, "dashboard.html", http.StatusOK, struct {
		basePageData
		TodayLabel string
		AsOfLabel  string
		Cards      []dashboardCardView
	}{
		basePageData: newBasePage(r, ws, T(lang, "dash.title"), "dashboard", r.URL.Query().Get("flash"), r.URL.Query().Get("error")),
		TodayLabel:   fmt.Sprintf("%s, %s", dayLabel, formatDateLocalized(lang, now)),
		AsOfLabel:    T(lang, "dash.as_of", now.Format("15:04")),
		Cards:        cards,
	})
}

func buildDashboardCard(lang string, st ProfileDashboardState, now time.Time) dashboardCardView {
	dec := st.Decision
	manualLocked := st.Profile.LockedUntil != nil && now.Before(*st.Profile.LockedUntil)

	statusLabel := T(lang, "dash.status.idle")
	badgeClass := "badge-ok"
	subtitle := T(lang, "dash.sub.ready")

	if !dec.Allowed {
		badgeClass = "badge-locked"
		switch dec.Reason {
		case policy.ReasonManualLock:
			statusLabel = T(lang, "dash.status.locked")
			subtitle = T(lang, "dash.sub.manual_lock")
		case policy.ReasonDayBlocked:
			statusLabel = T(lang, "dash.status.locked")
			subtitle = T(lang, "dash.sub.day_blocked")
		case policy.ReasonOutsideWindow:
			statusLabel = T(lang, "dash.status.window")
			badgeClass = "badge-warn"
			if dec.NextWindowStart != "" {
				subtitle = T(lang, "dash.sub.next_window", dec.NextWindowStart)
			} else {
				subtitle = T(lang, "dash.sub.outside_win")
			}
		case policy.ReasonDailyLimit:
			statusLabel = T(lang, "dash.status.exhausted")
			subtitle = T(lang, "dash.sub.daily_limit")
		}
	} else if len(st.ActiveClients) > 0 {
		statusLabel = T(lang, "dash.status.active")
		badgeClass = "badge-active"
		subtitle = T(lang, "dash.sub.active_on", strings.Join(st.ActiveClients, ", "))
	}

	remainingText := T(lang, "dash.rem_unlimited")
	if !dec.Allowed {
		remainingText = T(lang, "dash.rem_zero")
	} else if dec.RemainingSec >= 0 {
		remainingText = T(lang, "dash.rem_value", formatDurationLocalized(lang, dec.RemainingSec))
	}

	hasDaily := dec.DailyLimitSec >= 0
	pct := 0
	progClass := ""
	if hasDaily {
		if dec.DailyLimitSec == 0 {
			pct = 100
			progClass = "danger"
		} else {
			pct = (st.TotalUsedSec * 100) / dec.DailyLimitSec
			if pct > 100 {
				pct = 100
			}
			if pct >= 95 || !dec.Allowed {
				progClass = "danger"
			} else if pct >= 80 {
				progClass = "warn"
			}
		}
	}

	onlineSet := map[string]bool{}
	for _, oc := range st.OnlineClients {
		onlineSet[oc] = true
	}
	chips := make([]chipView, 0, len(st.MappedClients))
	for _, m := range st.MappedClients {
		chips = append(chips, chipView{
			Label:  m.ClientName + " (" + m.LinuxUsername + ")",
			Online: onlineSet[m.ClientName],
		})
	}

	usedStr := formatDurationLocalized(lang, st.TotalUsedSec)
	limitStr := formatDurationLocalized(lang, dec.DailyLimitSec)
	bonusText := ""
	if st.BonusMinToday != 0 {
		bonusText = T(lang, "dash.bonus_unit", st.BonusMinToday)
	}

	return dashboardCardView{
		ID:                st.Profile.ID,
		Name:              st.Profile.Name,
		Subtitle:          subtitle,
		StatusLabel:       statusLabel,
		BadgeClass:        badgeClass,
		RemainingText:     remainingText,
		HasDailyLimit:     hasDaily,
		ProgressPct:       pct,
		ProgressClass:     progClass,
		UsedLabel:         T(lang, "dash.used_label", usedStr),
		LimitLabel:        T(lang, "dash.limit_label", limitStr),
		BonusText:         bonusText,
		NoDailyLimitLabel: T(lang, "dash.no_daily_limit", usedStr),
		IsManuallyLocked:  manualLocked,
		Chips:             chips,
	}
}

func formatShortDuration(lang string, sec int) string {
	if sec <= 0 {
		return ""
	}
	mins := (sec + 59) / 60
	h := mins / 60
	m := mins % 60
	if h > 0 {
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%02d", h, m)
	}
	return fmt.Sprintf("%dm", m)
}

func niceChartScaleSec(maxSec int) int {
	mins := (maxSec + 59) / 60
	switch {
	case mins <= 60:
		return 60 * 60
	case mins <= 120:
		return 120 * 60
	case mins <= 180:
		return 180 * 60
	case mins <= 240:
		return 240 * 60
	default:
		// Round up to next even multiple of 2 hours so midpoint is a whole hour.
		hours := (mins + 119) / 120 * 2
		return hours * 3600
	}
}

func populateWeeklyChart(lang string, card *dashboardCardView, st ProfileDashboardState, series []DayUsageSummary, colorIdx map[string]int, now time.Time) {
	if len(series) == 0 {
		return
	}
	todayStr := now.Format("2006-01-02")

	rawMaxSec := 0
	totalWeekSec := 0
	seenLegend := map[string]bool{}
	var legend []chartLegendItem

	// Include mapped clients in legend even if 0 usage yet, plus any historical clients with usage.
	for _, m := range st.MappedClients {
		if !seenLegend[m.ClientID] {
			seenLegend[m.ClientID] = true
			legend = append(legend, chartLegendItem{
				ClientName: m.ClientName,
				ColorClass: fmt.Sprintf("bar-c%d", colorIdx[m.ClientID]),
			})
		}
	}

	for _, d := range series {
		if d.TotalSec > rawMaxSec {
			rawMaxSec = d.TotalSec
		}
		totalWeekSec += d.TotalSec
		for _, cu := range d.Clients {
			if !seenLegend[cu.ClientID] {
				seenLegend[cu.ClientID] = true
				legend = append(legend, chartLegendItem{
					ClientName: cu.ClientName,
					ColorClass: fmt.Sprintf("bar-c%d", colorIdx[cu.ClientID]),
				})
			}
		}
	}

	if st.Decision.DailyLimitSec > rawMaxSec && st.Decision.DailyLimitSec <= 8*3600 {
		rawMaxSec = st.Decision.DailyLimitSec
	}
	scaleSec := niceChartScaleSec(rawMaxSec)

	// Build columns oldest (LEFT, index 0) -> TODAY (RIGHT, index 6).
	days := make([]chartDayView, 0, len(series))
	for _, d := range series {
		segs := make([]chartSegmentView, 0, len(d.Clients))
		usedPctSum := 0
		for _, cu := range d.Clients {
			pct := (cu.UsedSec * 100) / scaleSec
			if pct < 3 && cu.UsedSec > 0 {
				pct = 3
			}
			if usedPctSum+pct > 100 {
				pct = 100 - usedPctSum
			}
			if pct <= 0 {
				continue
			}
			usedPctSum += pct
			idx := colorIdx[cu.ClientID]
			dur := formatDurationLocalized(lang, cu.UsedSec)
			segs = append(segs, chartSegmentView{
				ClientName: cu.ClientName,
				ColorClass: fmt.Sprintf("bar-c%d", idx),
				HeightPct:  pct,
				Tooltip:    fmt.Sprintf("%s: %s", cu.ClientName, dur),
				Duration:   dur,
			})
		}
		dayKey := policy.WeekdayKey(d.Time.Weekday())
		dayShort := T(lang, "weekday_short."+dayKey)
		dateLabel := formatDateLocalized(lang, d.Time)
		totalLong := formatDurationLocalized(lang, d.TotalSec)
		detailSummary := fmt.Sprintf("%s, %s · %s", dayShort, dateLabel, totalLong)
		if d.TotalSec == 0 {
			detailSummary = fmt.Sprintf("%s, %s · %s", dayShort, dateLabel, T(lang, "dash.week_day_empty"))
		}
		days = append(days, chartDayView{
			DayLabel:       dayShort,
			DateLabel:      dateLabel,
			TotalShort:     formatShortDuration(lang, d.TotalSec),
			TotalLong:      totalLong,
			IsToday:        d.Date == todayStr,
			HasUsage:       d.TotalSec > 0,
			Segments:       segs,
			DetailSummary:  detailSummary,
			DetailSegments: segs,
		})
	}

	avgSec := totalWeekSec / len(series)
	card.WeekDays = days
	card.WeekHasUsage = totalWeekSec > 0
	card.WeekTotalLabel = T(lang, "dash.week_total", formatDurationLocalized(lang, totalWeekSec))
	card.WeekAvgLabel = T(lang, "dash.week_avg", formatDurationLocalized(lang, avgSec))
	card.WeekYTopLabel = formatShortDuration(lang, scaleSec)
	card.WeekYMidLabel = formatShortDuration(lang, scaleSec/2)
	if st.Decision.DailyLimitSec > 0 && st.Decision.DailyLimitSec <= scaleSec {
		pct := (st.Decision.DailyLimitSec * 100) / scaleSec
		if pct > 0 && pct <= 100 {
			card.WeekLimitPct = pct
			card.WeekLimitLabel = T(lang, "dash.week_limit_line", formatShortDuration(lang, st.Decision.DailyLimitSec))
		}
	}
	card.WeekLegend = legend
}

// --- Quick Actions (Bonus / Lock / Unlock) ---

func (s *Server) handleProfileBonus(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	delta, err := strconv.Atoi(r.FormValue("delta_min"))
	if err != nil || delta == 0 || delta < -240 || delta > 240 {
		http.Redirect(w, r, "/?error="+url.QueryEscape(T(lang, "dash.err_bonus_invalid")), http.StatusSeeOther)
		return
	}
	today := s.now().In(s.loc).Format("2006-01-02")
	_, ver, err := s.store.AdjustBonus(id, today, delta)
	if err != nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape(T(lang, "dash.err_bonus_save")), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/?flash="+url.QueryEscape(T(lang, "dash.flash_bonus", delta)), http.StatusSeeOther)
}

func (s *Server) handleProfileLock(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	now := s.now().In(s.loc)
	endOfDay := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, s.loc)
	ver, err := s.store.SetProfileLock(id, &endOfDay)
	if err != nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape(T(lang, "dash.err_lock")), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/?flash="+url.QueryEscape(T(lang, "dash.flash_locked")), http.StatusSeeOther)
}

func (s *Server) handleProfileUnlock(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	ver, err := s.store.SetProfileLock(id, nil)
	if err != nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape(T(lang, "dash.err_unlock")), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/?flash="+url.QueryEscape(T(lang, "dash.flash_unlocked")), http.StatusSeeOther)
}

// --- Profiles CRUD ---

type dayFormRow struct {
	Key       string
	Label     string
	LimitStr  string
	WindowStr string
}

func buildDayFormRows(lang string, p Profile) []dayFormRow {
	rows := make([]dayFormRow, 0, len(policy.WeekdayKeys))
	for _, k := range policy.WeekdayKeys {
		limitStr := ""
		if v, ok := p.DailyLimitsMin[k]; ok {
			limitStr = strconv.Itoa(v)
		}
		spans, hasWin := p.Windows[k]
		rows = append(rows, dayFormRow{
			Key:       k,
			Label:     weekdayLabel(lang, k),
			LimitStr:  limitStr,
			WindowStr: policy.FormatWindowsInput(spans, hasWin),
		})
	}
	return rows
}

func defaultNewProfile() Profile {
	return Profile{
		GraceMinutes: 2,
		DailyLimitsMin: map[string]int{
			"mon": 60, "tue": 60, "wed": 60, "thu": 60, "fri": 90, "sat": 120, "sun": 120,
		},
		Windows: map[string][][2]string{
			"mon": {{"15:00", "19:30"}},
			"tue": {{"15:00", "19:30"}},
			"wed": {{"15:00", "19:30"}},
			"thu": {{"15:00", "19:30"}},
			"fri": {{"14:00", "20:30"}},
			"sat": {{"09:00", "20:30"}},
			"sun": {{"09:00", "19:30"}},
		},
	}
}

func (s *Server) handleProfileNewGet(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	p := defaultNewProfile()
	s.renderPage(w, "profile_form.html", http.StatusOK, struct {
		basePageData
		IsNew    bool
		Profile  Profile
		Days     []dayFormRow
		Mappings []ClientMapping
	}{
		basePageData: newBasePage(r, ws, T(lang, "profile.title_new"), "profile_new", "", ""),
		IsNew:        true,
		Profile:      p,
		Days:         buildDayFormRows(lang, p),
	})
}

func (s *Server) handleProfileEditGet(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	p, err := s.store.GetProfile(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	clients, _ := s.store.ListClients()
	var mappings []ClientMapping
	for _, c := range clients {
		for _, m := range c.Mappings {
			if m.ProfileID == p.ID {
				mappings = append(mappings, m)
			}
		}
	}
	s.renderPage(w, "profile_form.html", http.StatusOK, struct {
		basePageData
		IsNew    bool
		Profile  Profile
		Days     []dayFormRow
		Mappings []ClientMapping
	}{
		basePageData: newBasePage(r, ws, T(lang, "profile.title_edit", p.Name), "dashboard", r.URL.Query().Get("flash"), ""),
		IsNew:        false,
		Profile:      *p,
		Days:         buildDayFormRows(lang, *p),
		Mappings:     mappings,
	})
}

func parseProfileForm(lang string, r *http.Request, existingID string) (Profile, error) {
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		if lang == "en" {
			return Profile{}, errors.New("Name must not be empty")
		}
		return Profile{}, errors.New("Name darf nicht leer sein")
	}
	grace, err := strconv.Atoi(strings.TrimSpace(r.FormValue("grace_minutes")))
	if err != nil || grace < 0 || grace > 30 {
		if lang == "en" {
			return Profile{}, errors.New("Grace period must be between 0 and 30 minutes")
		}
		return Profile{}, errors.New("Karenzzeit muss zwischen 0 und 30 Minuten liegen")
	}

	limits := map[string]int{}
	windows := map[string][][2]string{}
	for _, k := range policy.WeekdayKeys {
		rawLim := strings.TrimSpace(r.FormValue("limit_" + k))
		if rawLim != "" {
			v, err := strconv.Atoi(rawLim)
			if err != nil || v < 0 || v > 1440 {
				if lang == "en" {
					return Profile{}, fmt.Errorf("%s: daily limit must be between 0 and 1440 minutes", weekdayLabel(lang, k))
				}
				return Profile{}, fmt.Errorf("%s: Tageslimit muss zwischen 0 und 1440 Minuten liegen", weekdayLabel(lang, k))
			}
			limits[k] = v
		}
		spans, present, err := policy.ParseWindowsInput(r.FormValue("window_" + k))
		if err != nil {
			return Profile{}, fmt.Errorf("%s: %w", weekdayLabel(lang, k), err)
		}
		if present {
			windows[k] = spans
		}
	}

	id := existingID
	if id == "" {
		id = MakeSlug(name)
	}
	return Profile{
		ID:             id,
		Name:           name,
		GraceMinutes:   grace,
		DailyLimitsMin: limits,
		Windows:        windows,
	}, nil
}

func (s *Server) handleProfileSavePost(isNew bool) func(http.ResponseWriter, *http.Request, *WebSession) {
	return func(w http.ResponseWriter, r *http.Request, ws *WebSession) {
		lang := detectLang(r)
		existingID := ""
		if !isNew {
			existingID = r.PathValue("id")
		}
		p, err := parseProfileForm(lang, r, existingID)
		if err != nil {
			s.renderPage(w, "profile_form.html", http.StatusBadRequest, struct {
				basePageData
				IsNew    bool
				Profile  Profile
				Days     []dayFormRow
				Mappings []ClientMapping
			}{
				basePageData: newBasePage(r, ws, T(lang, "profile.title_new"), "dashboard", "", err.Error()),
				IsNew:        isNew,
				Profile:      p,
				Days:         buildDayFormRows(lang, p),
			})
			return
		}

		ver, err := s.store.SaveProfile(p, isNew)
		if err != nil {
			msg := err.Error()
			if errors.Is(err, ErrAlreadyExists) {
				msg = T(lang, "profile.err_exists")
			}
			s.renderPage(w, "profile_form.html", http.StatusBadRequest, struct {
				basePageData
				IsNew    bool
				Profile  Profile
				Days     []dayFormRow
				Mappings []ClientMapping
			}{
				basePageData: newBasePage(r, ws, T(lang, "profile.title_new"), "dashboard", "", msg),
				IsNew:        isNew,
				Profile:      p,
				Days:         buildDayFormRows(lang, p),
			})
			return
		}
		s.broker.NotifyPolicyChanged(ver)
		http.Redirect(w, r, "/?flash="+url.QueryEscape(T(lang, "profile.flash_saved")), http.StatusSeeOther)
	}
}

func (s *Server) handleProfileDeletePost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	ver, err := s.store.DeleteProfile(id)
	if err != nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape(T(lang, "profile.err_delete")), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/?flash="+url.QueryEscape(T(lang, "profile.flash_deleted")), http.StatusSeeOther)
}

// --- Clients ---

type clientView struct {
	ID            string
	Name          string
	LastSeenLabel string
	Online        bool
	Mappings      []ClientMapping
}

func (s *Server) renderClientsPage(w http.ResponseWriter, r *http.Request, ws *WebSession, flash, errMsg, newToken, newTokenClient string) {
	lang := detectLang(r)
	clients, err := s.store.ListClients()
	if err != nil {
		http.Error(w, "Failed to load clients", http.StatusInternalServerError)
		return
	}
	profiles, _ := s.store.ListProfiles()
	now := s.now()
	onlineCutoff := now.UTC().Add(-90 * time.Second)

	views := make([]clientView, 0, len(clients))
	for _, c := range clients {
		lastSeenLabel := T(lang, "common.never")
		online := false
		if c.LastSeen != nil {
			lastSeenLabel = formatDateTimeLocalized(lang, c.LastSeen.In(s.loc))
			online = c.LastSeen.After(onlineCutoff)
		}
		views = append(views, clientView{
			ID:            c.ID,
			Name:          c.Name,
			LastSeenLabel: lastSeenLabel,
			Online:        online,
			Mappings:      c.Mappings,
		})
	}

	s.renderPage(w, "clients.html", http.StatusOK, struct {
		basePageData
		Clients        []clientView
		Profiles       []Profile
		NewToken       string
		NewTokenClient string
	}{
		basePageData:   newBasePage(r, ws, T(lang, "clients.title"), "clients", flash, errMsg),
		Clients:        views,
		Profiles:       profiles,
		NewToken:       newToken,
		NewTokenClient: newTokenClient,
	})
}

func (s *Server) handleClientsGet(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	s.renderClientsPage(w, r, ws, r.URL.Query().Get("flash"), r.URL.Query().Get("error"), "", "")
}

func (s *Server) handleClientNewPost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	name := strings.TrimSpace(r.FormValue("name"))
	c, rawToken, err := s.store.CreateClient(name)
	if err != nil {
		s.renderClientsPage(w, r, ws, "", err.Error(), "", "")
		return
	}
	s.renderClientsPage(w, r, ws, T(lang, "clients.flash_created"), "", rawToken, c.Name)
}

func (s *Server) handleClientRotatePost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	rawToken, err := s.store.RotateClientToken(id)
	if err != nil {
		s.renderClientsPage(w, r, ws, "", T(lang, "clients.err_rotate"), "", "")
		return
	}
	s.renderClientsPage(w, r, ws, T(lang, "clients.flash_rotated"), "", rawToken, id)
}

func (s *Server) handleClientDeletePost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	ver, err := s.store.DeleteClient(id)
	if err != nil {
		http.Redirect(w, r, "/clients?error="+url.QueryEscape(T(lang, "clients.err_delete")), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/clients?flash="+url.QueryEscape(T(lang, "clients.flash_deleted")), http.StatusSeeOther)
}

func (s *Server) handleClientMapPost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	linuxUser := strings.TrimSpace(r.FormValue("linux_username"))
	profileID := strings.TrimSpace(r.FormValue("profile_id"))
	ver, err := s.store.UpsertClientMapping(id, linuxUser, profileID)
	if err != nil {
		http.Redirect(w, r, "/clients?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/clients?flash="+url.QueryEscape(T(lang, "clients.flash_mapped")), http.StatusSeeOther)
}

func (s *Server) handleClientUnmapPost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	linuxUser := strings.TrimSpace(r.FormValue("linux_username"))
	ver, err := s.store.DeleteClientMapping(id, linuxUser)
	if err != nil {
		http.Redirect(w, r, "/clients?error="+url.QueryEscape(T(lang, "clients.err_unmap")), http.StatusSeeOther)
		return
	}
	s.broker.NotifyPolicyChanged(ver)
	http.Redirect(w, r, "/clients?flash="+url.QueryEscape(T(lang, "clients.flash_unmapped")), http.StatusSeeOther)
}

// --- Settings ---

type apiTokenView struct {
	ID            string
	Name          string
	LastSeenLabel string
}

type adminView struct {
	ID           int64
	Username     string
	Email        string
	Pending      bool
	CreatedLabel string
	IsCurrent    bool
}

func (s *Server) renderSettingsPage(w http.ResponseWriter, r *http.Request, ws *WebSession, flash, errMsg, newToken, newTokenName string, recoveryCodes []string) {
	lang := detectLang(r)
	ver, _ := s.store.PolicyVersion()
	totpEnabled := false
	totpPending := false
	totpSecret := ""
	otpauthURL := ""
	var totpQRDataURI template.URL
	if ws != nil {
		if totp, err := s.store.GetAdminTOTP(ws.AdminID); err == nil && totp != nil {
			if totp.Enabled {
				totpEnabled = true
			} else {
				totpPending = true
				totpSecret = totp.Secret
				otpauthURL = BuildOTPAuthURL("ScreenTime", ws.Username, totp.Secret)
				if png, err := qrcode.Encode(otpauthURL, qrcode.Medium, 220); err == nil {
					totpQRDataURI = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png))
				}
			}
		}
	}
	tokens, _ := s.store.ListAPITokens()
	views := make([]apiTokenView, 0, len(tokens))
	for _, t := range tokens {
		lastSeen := T(lang, "common.never")
		if t.LastSeen != nil {
			lastSeen = formatDateTimeLocalized(lang, t.LastSeen.In(s.loc))
		}
		views = append(views, apiTokenView{
			ID:            t.ID,
			Name:          t.Name,
			LastSeenLabel: lastSeen,
		})
	}
	currentEmail := ""
	if ws != nil {
		if current, err := s.store.GetAdminByID(ws.AdminID); err == nil {
			currentEmail = current.Email
		}
	}
	admins, _ := s.store.ListAdmins()
	adminViews := make([]adminView, 0, len(admins))
	for _, a := range admins {
		adminViews = append(adminViews, adminView{
			ID:           a.ID,
			Username:     a.Username,
			Email:        a.Email,
			Pending:      a.Pending,
			CreatedLabel: formatDateTimeLocalized(lang, a.CreatedAt.In(s.loc)),
			IsCurrent:    ws != nil && a.ID == ws.AdminID,
		})
	}
	s.renderPage(w, "settings.html", http.StatusOK, struct {
		basePageData
		Timezone        string
		PolicyVersion   int64
		SSEClients      int
		TOTPEnabled     bool
		TOTPPending     bool
		TOTPSecret      string
		OTPAuthURL      string
		TOTPQRDataURI   template.URL
		RecoveryCodes   []string
		Admins          []adminView
		EmailEnabled    bool
		CurrentEmail    string
		APITokens       []apiTokenView
		NewAPIToken     string
		NewAPITokenName string
	}{
		basePageData:    newBasePage(r, ws, T(lang, "settings.title"), "settings", flash, errMsg),
		Timezone:        s.loc.String(),
		PolicyVersion:   ver,
		SSEClients:      s.broker.SubscriberCount(),
		TOTPEnabled:     totpEnabled,
		TOTPPending:     totpPending,
		TOTPSecret:      totpSecret,
		OTPAuthURL:      otpauthURL,
		TOTPQRDataURI:   totpQRDataURI,
		RecoveryCodes:   recoveryCodes,
		Admins:          adminViews,
		EmailEnabled:    s.mailer != nil,
		CurrentEmail:    currentEmail,
		APITokens:       views,
		NewAPIToken:     newToken,
		NewAPITokenName: newTokenName,
	})
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	s.renderSettingsPage(w, r, ws, r.URL.Query().Get("flash"), r.URL.Query().Get("error"), "", "", nil)
}

func (s *Server) handleSettings2FASetupPost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	if totp, err := s.store.GetAdminTOTP(ws.AdminID); err == nil && totp.Enabled {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_enabled")), http.StatusSeeOther)
		return
	}
	secret, err := GenerateTOTPSecret()
	if err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_save")), http.StatusSeeOther)
		return
	}
	if err := s.store.SaveAdminTOTPSecret(ws.AdminID, secret); err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_save")), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.totp_flash_setup")), http.StatusSeeOther)
}

func (s *Server) handleSettings2FAEnablePost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	totp, err := s.store.GetAdminTOTP(ws.AdminID)
	if err != nil || totp == nil || totp.Enabled {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_setup")), http.StatusSeeOther)
		return
	}
	code := strings.TrimSpace(r.FormValue("code"))
	if !VerifyTOTP(totp.Secret, code, s.now()) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_code")), http.StatusSeeOther)
		return
	}
	if err := s.store.EnableAdminTOTP(ws.AdminID); err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_save")), http.StatusSeeOther)
		return
	}
	codes, hashes, err := GenerateRecoveryCodes()
	if err != nil || s.store.ReplaceAdminRecoveryCodes(ws.AdminID, hashes) != nil {
		_ = s.store.DisableAdminTOTP(ws.AdminID)
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_save")), http.StatusSeeOther)
		return
	}
	s.renderSettingsPage(w, r, ws, T(lang, "settings.totp_flash_enabled"), "", "", "", codes)
}

func (s *Server) handleSettings2FADisablePost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	admin, err := s.store.GetAdminByID(ws.AdminID)
	if err != nil || !VerifyPassword(r.FormValue("current_password"), admin.PasswordHash) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_password")), http.StatusSeeOther)
		return
	}
	totp, err := s.store.GetAdminTOTP(ws.AdminID)
	if err != nil || totp == nil || !totp.Enabled {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_setup")), http.StatusSeeOther)
		return
	}
	code := strings.TrimSpace(r.FormValue("code"))
	ok := VerifyTOTP(totp.Secret, code, s.now())
	if !ok {
		if normalized := NormalizeRecoveryCode(code); normalized != "" {
			used, err := s.store.ConsumeAdminRecoveryCode(ws.AdminID, HashToken(normalized))
			if err == nil && used {
				ok = true
			}
		}
	}
	if !ok {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_code")), http.StatusSeeOther)
		return
	}
	if err := s.store.DisableAdminTOTP(ws.AdminID); err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.totp_err_save")), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.totp_flash_disabled")), http.StatusSeeOther)
}

func (s *Server) handleSettingsAdminNewPost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	confirm := r.FormValue("password_confirm")

	redirectError := func(key string) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, key)), http.StatusSeeOther)
	}

	if username == "" {
		redirectError("settings.admins_err_user")
		return
	}
	if len(password) < 8 {
		redirectError("settings.admins_err_len")
		return
	}
	if password != confirm {
		redirectError("settings.admins_err_match")
		return
	}
	hash, err := HashPassword(password)
	if err != nil {
		redirectError("settings.admins_err_len")
		return
	}
	if err := s.store.CreateAdmin(username, hash); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			redirectError("settings.admins_err_exists")
		} else {
			redirectError("settings.admins_err_create")
		}
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.admins_flash_created")), http.StatusSeeOther)
}

func (s *Server) handleSettingsEmailPost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	redirectError := func(key string) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, key)), http.StatusSeeOther)
	}
	admin, err := s.store.GetAdminByID(ws.AdminID)
	if err != nil || !VerifyPassword(r.FormValue("current_password"), admin.PasswordHash) {
		redirectError("settings.email_err_password")
		return
	}
	email, err := NormalizeEmail(r.FormValue("email"))
	if err != nil {
		redirectError("settings.email_err_invalid")
		return
	}
	if err := s.store.UpdateAdminEmail(ws.AdminID, email); err != nil {
		if errors.Is(err, ErrEmailExists) {
			redirectError("settings.email_err_exists")
			return
		}
		redirectError("settings.email_err_save")
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.email_flash_saved")), http.StatusSeeOther)
}

func (s *Server) handleSettingsAdminInvitePost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	redirectError := func(key string) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, key)), http.StatusSeeOther)
	}
	if s.mailer == nil {
		redirectError("settings.admins_invite_disabled")
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	emailRaw := strings.TrimSpace(r.FormValue("email"))
	if username == "" {
		redirectError("settings.admins_err_user")
		return
	}
	email, err := NormalizeEmail(emailRaw)
	if err != nil {
		redirectError("settings.admins_invite_err_email")
		return
	}
	admin, raw, err := s.store.CreateAdminInvite(username, email, s.now())
	if err != nil {
		switch {
		case errors.Is(err, ErrEmailExists):
			redirectError("settings.admins_invite_err_email_exists")
		case errors.Is(err, ErrAlreadyExists):
			redirectError("settings.admins_err_exists")
		default:
			redirectError("settings.admins_err_create")
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	err = s.sendInviteEmail(ctx, lang, admin, raw)
	cancel()
	if err != nil {
		s.logger.Printf("invite email delivery failed: %v", err)
		if delErr := s.store.DeleteAdmin(admin.ID); delErr != nil {
			s.logger.Printf("cleanup of pending invited admin failed: %v", delErr)
		}
		redirectError("settings.admins_invite_err_send")
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.admins_invite_flash_sent")), http.StatusSeeOther)
}

func (s *Server) handleSettingsAdminDeletePost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	redirectError := func(key string) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, key)), http.StatusSeeOther)
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		redirectError("settings.admins_err_notfound")
		return
	}
	if ws != nil && id == ws.AdminID {
		redirectError("settings.admins_err_self")
		return
	}
	if err := s.store.DeleteAdmin(id); err != nil {
		switch {
		case errors.Is(err, ErrLastAdmin):
			redirectError("settings.admins_err_last")
		case errors.Is(err, ErrNotFound):
			redirectError("settings.admins_err_notfound")
		default:
			redirectError("settings.admins_err_delete")
		}
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.admins_flash_deleted")), http.StatusSeeOther)
}

func (s *Server) handleSettingsTokenNewPost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	name := strings.TrimSpace(r.FormValue("name"))
	tok, raw, err := s.store.CreateAPIToken(name)
	if err != nil {
		s.renderSettingsPage(w, r, ws, "", err.Error(), "", "", nil)
		return
	}
	s.renderSettingsPage(w, r, ws, T(lang, "settings.api_flash_created"), "", raw, tok.Name, nil)
}

func (s *Server) handleSettingsTokenDeletePost(w http.ResponseWriter, r *http.Request, _ *WebSession) {
	lang := detectLang(r)
	id := r.PathValue("id")
	if err := s.store.DeleteAPIToken(id); err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.api_err_revoke")), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.api_flash_revoked")), http.StatusSeeOther)
}

func (s *Server) handleSettingsPasswordPost(w http.ResponseWriter, r *http.Request, ws *WebSession) {
	lang := detectLang(r)
	cur := r.FormValue("current_password")
	next := r.FormValue("new_password")
	confirm := r.FormValue("confirm_password")

	admin, err := s.store.GetAdminByID(ws.AdminID)
	if err != nil || !VerifyPassword(cur, admin.PasswordHash) {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.pw_err_wrong")), http.StatusSeeOther)
		return
	}
	if len(next) < 8 {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.pw_err_len")), http.StatusSeeOther)
		return
	}
	if next != confirm {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.pw_err_match")), http.StatusSeeOther)
		return
	}
	hash, err := HashPassword(next)
	if err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.pw_err_len")), http.StatusSeeOther)
		return
	}
	if err := s.store.UpdateAdminPassword(ws.AdminID, hash, ws.TokenHash); err != nil {
		http.Redirect(w, r, "/settings?error="+url.QueryEscape(T(lang, "settings.pw_err_save")), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape(T(lang, "settings.pw_flash_saved")), http.StatusSeeOther)
}
