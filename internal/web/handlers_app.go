package web

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
)

type dashboardView struct {
	Stats    store.Stats
	Accounts []*store.Account
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.Stats(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	accounts, err := s.store.ListAccounts(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderApp(w, r, "dashboard", PageData{
		Title:  "Dashboard",
		Active: "dashboard",
		Data:   dashboardView{Stats: stats, Accounts: accounts},
	})
}

func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.store.ListAccounts(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	running := make(map[int64]bool, len(accounts))
	for _, a := range accounts {
		running[a.ID] = s.sync.IsRunning(a.ID)
	}
	s.renderApp(w, r, "accounts", PageData{
		Title:  "Accounts",
		Active: "accounts",
		Data:   accountsView{Accounts: accounts, Running: running},
	})
}

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	s.renderApp(w, r, "transfer", PageData{
		Title:  "Transfer",
		Active: "transfer",
	})
}

func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	s.renderApp(w, r, "tools", PageData{
		Title:  "Import / Export",
		Active: "tools",
	})
}

type settingsView struct {
	Sessions        int
	RecoveryCodes   int
	DataDir         string
	SyncConcurrency int
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r)
	sessions, err := s.store.CountSessions(r.Context(), user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	codes, err := s.store.CountUnusedRecoveryCodes(r.Context(), user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderApp(w, r, "settings", PageData{
		Title:  "Settings",
		Active: "settings",
		Data:   settingsView{Sessions: sessions, RecoveryCodes: codes, DataDir: s.cfg.DataDir, SyncConcurrency: s.cfg.SyncConcurrency},
	})
}

func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r)
	_ = r.ParseForm()
	current := r.PostFormValue("current_password")
	next := r.PostFormValue("new_password")
	confirm := r.PostFormValue("confirm_password")

	if ok, err := secure.VerifyPassword(user.PasswordHash, current); err != nil {
		s.serverError(w, r, err)
		return
	} else if !ok {
		s.redirectWithFlash(w, r, "/settings", "error", "Current password is wrong.")
		return
	}
	if utf8.RuneCountInString(next) < 10 {
		s.redirectWithFlash(w, r, "/settings", "error", "New password must be at least 10 characters long.")
		return
	}
	if len(next) > secure.MaxPasswordBytes {
		s.redirectWithFlash(w, r, "/settings", "error", "New password is too long.")
		return
	}
	if next != confirm {
		s.redirectWithFlash(w, r, "/settings", "error", "New passwords do not match.")
		return
	}
	if strings.EqualFold(next, user.Username) {
		s.redirectWithFlash(w, r, "/settings", "error", "Password must not be the username.")
		return
	}

	hash, err := secure.HashPassword(next)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.store.UpdatePassword(r.Context(), user.ID, hash); err != nil {
		s.serverError(w, r, err)
		return
	}
	if sess := sessionFromCtx(r); sess != nil {
		if err := s.store.DeleteUserSessions(r.Context(), user.ID, sess.TokenHash); err != nil {
			s.log.Warn("delete other sessions", "err", err)
		}
	}
	s.redirectWithFlash(w, r, "/settings", "success", "Password updated. Other sessions were signed out.")
}

func (s *Server) handleLogoutOthers(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r)
	if sess := sessionFromCtx(r); sess != nil {
		if err := s.store.DeleteUserSessions(r.Context(), user.ID, sess.TokenHash); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	s.redirectWithFlash(w, r, "/settings", "success", "All other sessions were signed out.")
}
