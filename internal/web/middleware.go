package web

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
)

type ctxKey int

const (
	ctxUser ctxKey = iota
	ctxSession
	ctxCSRF
)

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic while handling request",
					"method", r.Method, "path", r.URL.Path, "panic", rec,
					"stack", string(debug.Stack()))
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		level := slog.LevelInfo
		switch {
		case status >= 500:
			level = slog.LevelError
		case status >= 400:
			level = slog.LevelWarn
		}
		if strings.HasPrefix(r.URL.Path, "/static/") {
			level = slog.LevelDebug
		}
		s.log.Log(r.Context(), level, "request",
			"method", r.Method, "path", r.URL.Path, "status", status,
			"duration", time.Since(start).Round(time.Millisecond), "ip", s.clientIP(r))
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self'; connect-src 'self'; font-src 'self'; object-src 'none'; "+
				"base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		if s.isHTTPS(r) {
			// Only meaningful (and only safe) when the browser actually uses TLS.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "public, max-age=86400")
		} else {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// bodyLimit caps request bodies. Forms are small; file uploads will get their
// own, larger limit when the import/export milestone lands.
func (s *Server) bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// csrfCookie guarantees that anonymous visitors have a CSRF token cookie and
// stores the token in the request context for templates and comparisons.
func (s *Server) csrfCookie(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if c, err := r.Cookie(csrfCookieName); err == nil {
			token = c.Value
		}
		if len(token) < 20 {
			token = secure.RandomToken(32)
			// #nosec G124 -- Secure is derived from TLS or a trusted proxy.
			http.SetCookie(w, &http.Cookie{
				Name:     csrfCookieName,
				Value:    token,
				Path:     "/",
				HttpOnly: true,
				Secure:   s.isHTTPS(r),
				SameSite: http.SameSiteStrictMode,
				MaxAge:   int((7 * 24 * time.Hour).Seconds()),
			})
		}
		ctx := context.WithValue(r.Context(), ctxCSRF, token)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// auth resolves the session, enforces setup/login redirects and validates CSRF
// tokens for unsafe methods.
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/healthz" || strings.HasPrefix(path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}

		ctx := r.Context()
		userCount, err := s.store.CountUsers(ctx)
		if err != nil {
			s.serverError(w, r, err)
			return
		}

		var sess *store.Session
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
			sess, err = s.store.SessionByToken(ctx, c.Value)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
		}

		var user *store.User
		if sess != nil {
			user, err = s.store.UserByID(ctx, sess.UserID)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			if user == nil {
				_ = s.store.DeleteSession(ctx, sess.TokenHash)
				sess = nil
			}
		}
		if sess != nil {
			ctx = context.WithValue(ctx, ctxSession, sess)
		}
		authed := sess != nil && sess.Stage == store.StageAuth && user != nil
		if authed {
			ctx = context.WithValue(ctx, ctxUser, user)
		}
		r = r.WithContext(ctx)

		// CSRF protection for every unsafe request, before any handler runs.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			expected := ""
			if sess != nil {
				expected = sess.CSRF
			} else if token, ok := ctx.Value(ctxCSRF).(string); ok {
				expected = token
			}
			got := r.Header.Get("X-CSRF-Token")
			if got == "" {
				got = r.PostFormValue("_csrf")
			}
			if expected == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(got)) != 1 {
				http.Error(w, "invalid or missing CSRF token", http.StatusForbidden)
				return
			}
			// Defense in depth: browsers send Origin on cross-site POSTs. If it
			// is present it must match the host we are serving.
			if origin := r.Header.Get("Origin"); origin != "" && !s.sameOrigin(r, origin) {
				http.Error(w, "cross-origin request rejected", http.StatusForbidden)
				return
			}
		}

		if userCount == 0 {
			switch path {
			case "/setup", "/setup/2fa", "/setup/done":
				next.ServeHTTP(w, r)
			default:
				http.Redirect(w, r, "/setup", http.StatusSeeOther)
			}
			return
		}

		public := path == "/login" || path == "/login/2fa" || path == "/setup" || path == "/setup/2fa"
		if !authed {
			if public {
				next.ServeHTTP(w, r)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		// Authenticated users should not see login/setup pages.
		switch path {
		case "/login", "/login/2fa", "/setup", "/setup/2fa":
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func userFromCtx(r *http.Request) *store.User {
	if u, ok := r.Context().Value(ctxUser).(*store.User); ok {
		return u
	}
	return nil
}

func sessionFromCtx(r *http.Request) *store.Session {
	if sess, ok := r.Context().Value(ctxSession).(*store.Session); ok {
		return sess
	}
	return nil
}

func csrfToken(r *http.Request) string {
	if sess := sessionFromCtx(r); sess != nil {
		return sess.CSRF
	}
	if token, ok := r.Context().Value(ctxCSRF).(string); ok {
		return token
	}
	return ""
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if net.ParseIP(first) != nil {
				return first
			}
		}
		if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" && net.ParseIP(xr) != nil {
			return xr
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if s.cfg.TrustProxy {
		return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	}
	return false
}

// sameOrigin compares the Origin header host with the request host. When a
// trusted proxy is configured, X-Forwarded-Host is accepted as well.
func (s *Server) sameOrigin(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if s.cfg.TrustProxy {
		if xfh := r.Header.Get("X-Forwarded-Host"); xfh != "" {
			host := strings.TrimSpace(strings.Split(xfh, ",")[0])
			if strings.EqualFold(u.Host, host) {
				return true
			}
		}
	}
	return false
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	// #nosec G124 -- Secure is derived from TLS or a trusted proxy.
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	// #nosec G124 -- Secure is derived from TLS or a trusted proxy.
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (s *Server) setFlash(w http.ResponseWriter, r *http.Request, kind, msg string) {
	value := kind + "\x00" + msg
	sealed, err := secure.EncryptString(s.key, value)
	if err != nil {
		s.log.Warn("seal flash message", "err", err)
		return
	}
	// #nosec G124 -- Secure is derived from TLS or a trusted proxy.
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookieName,
		Value:    sealed,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(flashTTL.Seconds()),
	})
}

func (s *Server) popFlash(w http.ResponseWriter, r *http.Request) (kind, msg string) {
	c, err := r.Cookie(flashCookieName)
	if err != nil || c.Value == "" {
		return "", ""
	}
	// #nosec G124 -- deletion cookie; Secure is derived from TLS or proxy.
	http.SetCookie(w, &http.Cookie{
		Name: flashCookieName, Value: "", Path: "/", HttpOnly: true,
		Secure: s.isHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: -1,
	})
	value, err := secure.DecryptString(s.key, c.Value)
	if err != nil {
		return "", ""
	}
	kind, msg, _ = strings.Cut(value, "\x00")
	return kind, msg
}

func (s *Server) redirectWithFlash(w http.ResponseWriter, r *http.Request, path, kind, msg string) {
	// Only local dashboard paths are allowed.
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "://") {
		path = "/"
	}
	s.setFlash(w, r, kind, msg)
	// #nosec G710 -- path is a local, server-constructed route.
	http.Redirect(w, r, path, http.StatusSeeOther)
}
