package server

import (
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"
)

// Config holds runtime settings for screentime-server.
type Config struct {
	Location     *time.Location
	TrustProxy   bool
	Logger       *log.Logger
	SSEKeepalive time.Duration
	Now          func() time.Time
	Mailer       Mailer
	PublicURL    string
}

// Server serves both the parent Web-UI/PWA and the /api/v1/client/* protocol.
type Server struct {
	store        *Store
	broker       *SSEBroker
	limiter      *LoginRateLimiter
	resetLimiter *LoginRateLimiter
	templates    map[string]*template.Template
	loc          *time.Location
	trustProxy   bool
	logger       *log.Logger
	sseKeepalive time.Duration
	now          func() time.Time
	mailer       Mailer
	publicURL    string
	mux          *http.ServeMux
}

// New constructs a configured Server instance.
func New(store *Store, cfg Config) (*Server, error) {
	tmpls, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	loc := cfg.Location
	if loc == nil {
		loc = time.Local
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	keepalive := cfg.SSEKeepalive
	if keepalive <= 0 {
		keepalive = 25 * time.Second
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	publicURL := ""
	if cfg.Mailer != nil || strings.TrimSpace(cfg.PublicURL) != "" {
		var err error
		publicURL, err = NormalizePublicURL(cfg.PublicURL)
		if err != nil {
			return nil, err
		}
		if cfg.Mailer == nil {
			publicURL = ""
		}
	}

	s := &Server{
		store:        store,
		broker:       NewSSEBroker(),
		limiter:      NewLoginRateLimiter(5, time.Minute),
		resetLimiter: NewLoginRateLimiter(5, time.Minute),
		templates:    tmpls,
		loc:          loc,
		trustProxy:   cfg.TrustProxy,
		logger:       logger,
		sseKeepalive: keepalive,
		now:          nowFn,
		mailer:       cfg.Mailer,
		publicURL:    publicURL,
		mux:          http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	// Health, help, legal notice, language switch & PWA assets
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /help", s.handleHelpGet)
	s.mux.HandleFunc("GET /legal", s.handleLegalGet)
	s.mux.HandleFunc("GET /lang/{code}", s.handleLangSwitch)
	s.mux.HandleFunc("GET /manifest.json", s.handleManifest)
	s.mux.HandleFunc("GET /sw.js", s.handleServiceWorker)
	s.mux.Handle("GET /static/", s.staticFileHandler())

	// Client API (Bearer token auth for Linux client agents)
	s.mux.HandleFunc("GET /api/v1/client/policy", s.handleClientPolicy)
	s.mux.HandleFunc("POST /api/v1/client/heartbeat", s.handleClientHeartbeat)
	s.mux.HandleFunc("GET /api/v1/client/events", s.handleClientEvents)

	// Admin REST API (scoped API token auth for Home Assistant & automations)
	s.mux.HandleFunc("GET /api/v1/admin/profiles", s.handleAdminProfilesList)
	s.mux.HandleFunc("GET /api/v1/admin/profiles/{id}", s.handleAdminProfileGet)
	s.mux.HandleFunc("POST /api/v1/admin/profiles/{id}/bonus", s.handleAdminProfileBonus)
	s.mux.HandleFunc("POST /api/v1/admin/profiles/{id}/lock", s.handleAdminProfileLock)
	s.mux.HandleFunc("POST /api/v1/admin/profiles/{id}/unlock", s.handleAdminProfileUnlock)

	// Setup & Login
	s.mux.HandleFunc("GET /setup", s.handleSetupGet)
	s.mux.HandleFunc("POST /setup", s.handleSetupPost)
	s.mux.HandleFunc("GET /login", s.handleLoginGet)
	s.mux.HandleFunc("POST /login", s.handleLoginPost)
	s.mux.HandleFunc("GET /login/2fa", s.handleLogin2FAGet)
	s.mux.HandleFunc("POST /login/2fa", s.handleLogin2FAPost)
	s.mux.HandleFunc("GET /forgot-password", s.handleForgotPasswordGet)
	s.mux.HandleFunc("POST /forgot-password", s.handleForgotPasswordPost)
	s.mux.HandleFunc("GET /invite/{token}", s.handleInviteGet)
	s.mux.HandleFunc("POST /invite/{token}", s.handleInvitePost)
	s.mux.HandleFunc("GET /reset-password/{token}", s.handleResetPasswordGet)
	s.mux.HandleFunc("POST /reset-password/{token}", s.handleResetPasswordPost)
	s.mux.HandleFunc("POST /logout", s.requireAuth(s.handleLogoutPost))

	// Web UI (authenticated + CSRF)
	s.mux.HandleFunc("GET /{$}", s.requireAuth(s.handleDashboard))
	s.mux.HandleFunc("GET /profiles/new", s.requireAuth(s.handleProfileNewGet))
	s.mux.HandleFunc("POST /profiles/new", s.requireAuth(s.handleProfileSavePost(true)))
	s.mux.HandleFunc("GET /profiles/{id}", s.requireAuth(s.handleProfileEditGet))
	s.mux.HandleFunc("POST /profiles/{id}", s.requireAuth(s.handleProfileSavePost(false)))
	s.mux.HandleFunc("POST /profiles/{id}/delete", s.requireAuth(s.handleProfileDeletePost))
	s.mux.HandleFunc("POST /profiles/{id}/bonus", s.requireAuth(s.handleProfileBonus))
	s.mux.HandleFunc("POST /profiles/{id}/lock", s.requireAuth(s.handleProfileLock))
	s.mux.HandleFunc("POST /profiles/{id}/unlock", s.requireAuth(s.handleProfileUnlock))

	s.mux.HandleFunc("GET /clients", s.requireAuth(s.handleClientsGet))
	s.mux.HandleFunc("POST /clients/new", s.requireAuth(s.handleClientNewPost))
	s.mux.HandleFunc("POST /clients/{id}/rotate", s.requireAuth(s.handleClientRotatePost))
	s.mux.HandleFunc("POST /clients/{id}/delete", s.requireAuth(s.handleClientDeletePost))
	s.mux.HandleFunc("POST /clients/{id}/map", s.requireAuth(s.handleClientMapPost))
	s.mux.HandleFunc("POST /clients/{id}/unmap", s.requireAuth(s.handleClientUnmapPost))

	s.mux.HandleFunc("GET /settings", s.requireAuth(s.handleSettingsGet))
	s.mux.HandleFunc("POST /settings/password", s.requireAuth(s.handleSettingsPasswordPost))
	s.mux.HandleFunc("POST /settings/email", s.requireAuth(s.handleSettingsEmailPost))
	s.mux.HandleFunc("POST /settings/2fa/setup", s.requireAuth(s.handleSettings2FASetupPost))
	s.mux.HandleFunc("POST /settings/2fa/enable", s.requireAuth(s.handleSettings2FAEnablePost))
	s.mux.HandleFunc("POST /settings/2fa/disable", s.requireAuth(s.handleSettings2FADisablePost))
	s.mux.HandleFunc("POST /settings/admins/new", s.requireAuth(s.handleSettingsAdminNewPost))
	s.mux.HandleFunc("POST /settings/admins/invite", s.requireAuth(s.handleSettingsAdminInvitePost))
	s.mux.HandleFunc("POST /settings/admins/{id}/delete", s.requireAuth(s.handleSettingsAdminDeletePost))
	s.mux.HandleFunc("POST /settings/tokens/new", s.requireAuth(s.handleSettingsTokenNewPost))
	s.mux.HandleFunc("POST /settings/tokens/{id}/delete", s.requireAuth(s.handleSettingsTokenDeletePost))
}

// ServeHTTP wraps the router with baseline security headers.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	s.mux.ServeHTTP(w, r)
}
