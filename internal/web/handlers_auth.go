package web

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{2,31}$`)

type pendingSetup struct {
	Username     string `json:"u"`
	PasswordHash string `json:"p"`
	Secret       string `json:"s"`
	OTPURL       string `json:"o"`
	CreatedAt    int64  `json:"t"`
}

func dummyPasswordHash() (string, error) {
	return secure.HashPassword("imap-sync dummy password used only for timing")
}

// --- Setup -----------------------------------------------------------------

func (s *Server) handleSetupGet(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.CountUsers(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderAuth(w, r, "setup", PageData{Title: "Create admin account"})
}

func (s *Server) handleSetupPost(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.CountUsers(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	confirm := r.PostFormValue("confirm")

	fail := func(msg string) {
		w.WriteHeader(http.StatusBadRequest)
		s.renderAuth(w, r, "setup", PageData{Title: "Create admin account", Error: msg, Data: username})
	}

	if !usernameRe.MatchString(username) {
		fail("Username must be 3–32 characters: letters, digits, dot, dash or underscore.")
		return
	}
	if utf8.RuneCountInString(password) < 10 {
		fail("Password must be at least 10 characters long.")
		return
	}
	if len(password) > secure.MaxPasswordBytes {
		fail("Password is too long.")
		return
	}
	if password != confirm {
		fail("Passwords do not match.")
		return
	}
	if strings.EqualFold(password, username) {
		fail("Password must not be the username.")
		return
	}

	hash, err := secure.HashPassword(password)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "imap-sync",
		AccountName: username,
		Period:      30,
		Digits:      otp.DigitsSix,
		Algorithm:   otp.AlgorithmSHA1,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	pending := pendingSetup{
		Username:     username,
		PasswordHash: hash,
		Secret:       key.Secret(),
		OTPURL:       key.URL(),
		CreatedAt:    time.Now().Unix(),
	}
	// #nosec G117 -- this value is AES-GCM sealed before it reaches the cookie.
	raw, err := json.Marshal(pending)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.setSealedCookie(w, r, setupCookieName, string(raw), setupPending)
	http.Redirect(w, r, "/setup/2fa", http.StatusSeeOther)
}

func (s *Server) handleSetup2FAGet(w http.ResponseWriter, r *http.Request) {
	if n, err := s.store.CountUsers(r.Context()); err != nil {
		s.serverError(w, r, err)
		return
	} else if n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	pending, ok := s.readPendingSetup(r)
	if !ok {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	qr, err := qrDataURI(pending.OTPURL)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderAuth(w, r, "setup_2fa", PageData{
		Title: "Set up two-factor authentication",
		Data: map[string]string{
			"Username": pending.Username,
			"Secret":   pending.Secret,
			"QR":       qr,
		},
	})
}

func (s *Server) handleSetup2FAPost(w http.ResponseWriter, r *http.Request) {
	if n, err := s.store.CountUsers(r.Context()); err != nil {
		s.serverError(w, r, err)
		return
	} else if n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	pending, ok := s.readPendingSetup(r)
	if !ok {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	code := strings.TrimSpace(r.PostFormValue("code"))
	if !validateTOTP(code, pending.Secret) {
		qr, _ := qrDataURI(pending.OTPURL)
		w.WriteHeader(http.StatusBadRequest)
		s.renderAuth(w, r, "setup_2fa", PageData{
			Title: "Set up two-factor authentication",
			Error: "That code is not valid. Check your authenticator app and try again.",
			Data: map[string]string{
				"Username": pending.Username,
				"Secret":   pending.Secret,
				"QR":       qr,
			},
		})
		return
	}

	secretEnc, err := secure.Encrypt(s.key, []byte(pending.Secret))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	user, err := s.store.CreateUser(r.Context(), pending.Username, pending.PasswordHash, secretEnc, true)
	if err != nil {
		if errors.Is(err, store.ErrAlreadySetup) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		s.serverError(w, r, err)
		return
	}

	codes, err := s.generateRecoveryCodes(r, user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	_, raw, err := s.store.CreateSession(r.Context(), user.ID, store.StageAuth, sessionTTL, s.clientIP(r), r.UserAgent())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.setSessionCookie(w, r, raw, sessionTTL)
	s.clearCookie(w, r, setupCookieName)

	encoded, _ := json.Marshal(codes)
	s.setSealedCookie(w, r, setupCodesCookieName, string(encoded), 10*time.Minute)

	http.Redirect(w, r, "/setup/done", http.StatusSeeOther)
}

func (s *Server) handleSetupDone(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readSealed(r, setupCodesCookieName)
	if !ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	var codes []string
	if err := json.Unmarshal([]byte(raw), &codes); err != nil || len(codes) == 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderApp(w, r, "setup_done", PageData{
		Title:  "Setup complete",
		Active: "",
		Data:   map[string]any{"Codes": codes},
	})
}

// --- Login -----------------------------------------------------------------

func (s *Server) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	s.renderAuth(w, r, "login", PageData{Title: "Sign in"})
}

func (s *Server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	ip := s.clientIP(r)
	limitKey := strings.ToLower(ip + "|" + username)
	ipKey := "ip:" + ip

	if ok, wait := s.checkLoginLimit(ipKey, limitKey); !ok {
		w.WriteHeader(http.StatusTooManyRequests)
		s.renderAuth(w, r, "login", PageData{
			Title: "Sign in",
			Error: fmt.Sprintf("Too many failed attempts. Try again in %s.", wait.Round(time.Second)),
			Data:  username,
		})
		return
	}

	user, err := s.store.UserByUsername(r.Context(), username)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	valid := false
	if user != nil {
		valid, err = secure.VerifyPassword(user.PasswordHash, password)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
	} else if s.dummyPwd != "" {
		_, _ = secure.VerifyPassword(s.dummyPwd, password)
	}

	if !valid {
		s.failLogin(ipKey, limitKey)
		time.Sleep(250 * time.Millisecond)
		w.WriteHeader(http.StatusUnauthorized)
		s.renderAuth(w, r, "login", PageData{
			Title: "Sign in",
			Error: "Invalid username or password.",
			Data:  username,
		})
		return
	}
	s.resetLogin(ipKey, limitKey)

	if user.TOTPEnabled {
		_, raw, err := s.store.CreateSession(r.Context(), user.ID, store.StageTOTP, totpStageTTL, ip, r.UserAgent())
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.setSessionCookie(w, r, raw, totpStageTTL)
		http.Redirect(w, r, "/login/2fa", http.StatusSeeOther)
		return
	}

	// TOTP is mandatory, but keep a safe fallback for a user row created
	// before 2FA was enabled.
	_, raw, err := s.store.CreateSession(r.Context(), user.ID, store.StageAuth, sessionTTL, ip, r.UserAgent())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.setSessionCookie(w, r, raw, sessionTTL)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogin2FAGet(w http.ResponseWriter, r *http.Request) {
	sess := sessionFromCtx(r)
	if sess == nil || sess.Stage != store.StageTOTP {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	user, err := s.store.UserByID(r.Context(), sess.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if user == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderAuth(w, r, "login_2fa", PageData{Title: "Two-factor authentication", Data: user.Username})
}

func (s *Server) handleLogin2FAPost(w http.ResponseWriter, r *http.Request) {
	sess := sessionFromCtx(r)
	if sess == nil || sess.Stage != store.StageTOTP {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	user, err := s.store.UserByID(r.Context(), sess.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if user == nil || !user.TOTPEnabled {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	ip := s.clientIP(r)
	limitKey := strings.ToLower(ip + "|" + user.Username)
	ipKey := "ip:" + ip
	if ok, wait := s.checkLoginLimit(ipKey, limitKey); !ok {
		w.WriteHeader(http.StatusTooManyRequests)
		s.renderAuth(w, r, "login_2fa", PageData{
			Title: "Two-factor authentication",
			Error: fmt.Sprintf("Too many failed attempts. Try again in %s.", wait.Round(time.Second)),
			Data:  user.Username,
		})
		return
	}

	_ = r.ParseForm()
	recovery := strings.TrimSpace(r.PostFormValue("recovery"))
	code := strings.TrimSpace(r.PostFormValue("code"))

	ok := false
	if recovery != "" {
		ok, err = s.store.ConsumeRecoveryCode(r.Context(), user.ID, s.key, recovery)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
	} else if code != "" {
		secret, err := secure.Decrypt(s.key, user.TOTPSecretEnc)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if step, valid := validateTOTPStep(code, string(secret), time.Now()); valid {
			ok, err = s.store.ConsumeTOTPStep(r.Context(), user.ID, step)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
		}
	}

	if !ok {
		s.failLogin(ipKey, limitKey)
		time.Sleep(250 * time.Millisecond)
		w.WriteHeader(http.StatusUnauthorized)
		s.renderAuth(w, r, "login_2fa", PageData{
			Title: "Two-factor authentication",
			Error: "Invalid code. Try again or use a recovery code.",
			Data:  user.Username,
		})
		return
	}

	// Rotate the session identifier when promoting to a full session.
	_, raw, err := s.store.CreateSession(r.Context(), user.ID, store.StageAuth, sessionTTL, ip, r.UserAgent())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.store.DeleteSession(r.Context(), sess.TokenHash); err != nil {
		s.log.Warn("delete totp session", "err", err)
	}
	s.setSessionCookie(w, r, raw, sessionTTL)
	s.resetLogin(ipKey, limitKey)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if sess := sessionFromCtx(r); sess != nil {
		if err := s.store.DeleteSession(r.Context(), sess.TokenHash); err != nil {
			s.log.Warn("delete session", "err", err)
		}
	}
	s.clearSessionCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- Helpers ---------------------------------------------------------------

func (s *Server) generateRecoveryCodes(r *http.Request, userID int64) ([]string, error) {
	codes := make([]string, 0, 10)
	hashes := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		code := secure.RecoveryCode()
		codes = append(codes, code)
		hashes = append(hashes, secure.RecoveryHash(s.key, code))
	}
	if err := s.store.ReplaceRecoveryCodes(r.Context(), userID, hashes); err != nil {
		return nil, err
	}
	return codes, nil
}

func validateTOTP(code, secret string) bool {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return false
	}
	ok, err := totp.ValidateCustom(code, secret, time.Now().UTC(), totp.ValidateOpts{
		Period:    30,
		Skew:      1,
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	})
	return err == nil && ok
}

// validateTOTPStep checks the current and previous 30-second window and
// returns the matching time step. The step is stored after a successful login
// so the same code cannot be replayed.
func validateTOTPStep(code, secret string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	current := now.Unix() / 30
	opts := totp.ValidateOpts{
		Period:    30,
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	}
	for _, step := range []int64{current, current - 1} {
		expected, err := totp.GenerateCodeCustom(secret, time.Unix(step*30, 0).UTC(), opts)
		if err == nil && subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func qrDataURI(otpURL string) (string, error) {
	key, err := otp.NewKeyFromURL(otpURL)
	if err != nil {
		return "", err
	}
	img, err := key.Image(220, 220)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func (s *Server) setSealedCookie(w http.ResponseWriter, r *http.Request, name, value string, ttl time.Duration) {
	sealed, err := secure.EncryptString(s.key, value)
	if err != nil {
		s.log.Error("seal cookie", "name", name, "err", err)
		return
	}
	// #nosec G124 -- Secure is derived from TLS or a trusted proxy.
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    sealed,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

func (s *Server) readSealed(r *http.Request, name string) (string, bool) {
	c, err := r.Cookie(name)
	if err != nil || c.Value == "" {
		return "", false
	}
	value, err := secure.DecryptString(s.key, c.Value)
	if err != nil {
		return "", false
	}
	return value, true
}

func (s *Server) readPendingSetup(r *http.Request) (*pendingSetup, bool) {
	raw, ok := s.readSealed(r, setupCookieName)
	if !ok {
		return nil, false
	}
	var p pendingSetup
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, false
	}
	if p.Username == "" || p.PasswordHash == "" || p.Secret == "" || p.OTPURL == "" {
		return nil, false
	}
	if time.Since(time.Unix(p.CreatedAt, 0)) > setupPending {
		return nil, false
	}
	return &p, true
}

func (s *Server) clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	// #nosec G124 -- deletion cookie; Secure is derived from TLS or proxy.
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}
