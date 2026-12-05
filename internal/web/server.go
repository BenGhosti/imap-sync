// Package web implements the HTTP server, authentication and the embedded UI.
package web

import (
	"embed"
	"log/slog"
	"net/http"
	"time"

	"github.com/BenGhosti/imap-sync/internal/config"
	"github.com/BenGhosti/imap-sync/internal/store"
)

//go:embed templates static
var assets embed.FS

const (
	sessionCookieName    = "imapsync_sess"
	csrfCookieName       = "imapsync_csrf"
	flashCookieName      = "imapsync_flash"
	setupCookieName      = "imapsync_setup"
	setupCodesCookieName = "imapsync_setup_codes"

	sessionTTL    = 12 * time.Hour
	totpStageTTL  = 10 * time.Minute
	setupPending  = 15 * time.Minute
	flashTTL      = 30 * time.Second
	maxLoginTries = 5
	loginWindow   = 15 * time.Minute
	lockoutTime   = 15 * time.Minute

	maxRequestBodyBytes = 2 << 20 // 2 MiB
	maxIPLoginTries     = 20
)

// Server holds all dependencies of the web layer.
type Server struct {
	cfg       config.Config
	store     *store.Store
	key       []byte
	log       *slog.Logger
	version   string
	limiter   *loginLimiter
	ipLimiter *loginLimiter
	dummyPwd  string
}

// New constructs the web server.
func New(cfg config.Config, st *store.Store, key []byte, log *slog.Logger, version string) *Server {
	s := &Server{
		cfg:       cfg,
		store:     st,
		key:       key,
		log:       log,
		version:   version,
		limiter:   newLoginLimiter(maxLoginTries, loginWindow, lockoutTime),
		ipLimiter: newLoginLimiter(maxIPLoginTries, loginWindow, lockoutTime),
	}
	// Used to keep failed logins for unknown users roughly as expensive as
	// failed logins for existing users.
	if hash, err := dummyPasswordHash(); err == nil {
		s.dummyPwd = hash
	}
	return s
}

// Handler returns the fully wrapped HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /static/", http.FileServerFS(assets))
	mux.HandleFunc("GET /healthz", s.handleHealth)

	// Authentication / first-run setup.
	mux.HandleFunc("GET /setup", s.handleSetupGet)
	mux.HandleFunc("POST /setup", s.handleSetupPost)
	mux.HandleFunc("GET /setup/2fa", s.handleSetup2FAGet)
	mux.HandleFunc("POST /setup/2fa", s.handleSetup2FAPost)
	mux.HandleFunc("GET /setup/done", s.handleSetupDone)
	mux.HandleFunc("GET /login", s.handleLoginGet)
	mux.HandleFunc("POST /login", s.handleLoginPost)
	mux.HandleFunc("GET /login/2fa", s.handleLogin2FAGet)
	mux.HandleFunc("POST /login/2fa", s.handleLogin2FAPost)
	mux.HandleFunc("POST /logout", s.handleLogout)

	// Application pages.
	mux.HandleFunc("GET /{$}", s.handleDashboard)
	mux.HandleFunc("GET /accounts", s.handleAccounts)
	mux.HandleFunc("GET /transfer", s.handleTransfer)
	mux.HandleFunc("GET /tools", s.handleTools)
	mux.HandleFunc("GET /settings", s.handleSettings)
	mux.HandleFunc("POST /settings/password", s.handlePasswordChange)
	mux.HandleFunc("POST /settings/sessions", s.handleLogoutOthers)

	// Middleware order: recover outermost, then logging and hardening.
	return s.recoverer(s.logRequests(s.securityHeaders(s.bodyLimit(s.csrfCookie(s.auth(mux))))))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("database unavailable\n"))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}
