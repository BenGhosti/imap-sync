package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BenGhosti/imap-sync/internal/store"
)

// PageData is passed to every application template.
type PageData struct {
	Title     string
	Active    string
	User      *store.User
	CSRF      string
	Flash     string
	FlashKind string
	Error     string
	Version   string
	Data      any
}

func (s *Server) renderApp(w http.ResponseWriter, r *http.Request, page string, data PageData) {
	data.User = userFromCtx(r)
	data.CSRF = csrfToken(r)
	data.Version = s.version
	if kind, msg := s.popFlash(w, r); msg != "" {
		data.FlashKind, data.Flash = kind, msg
	}
	s.render(w, r, "templates/layout.html", page, data)
}

func (s *Server) renderAuth(w http.ResponseWriter, r *http.Request, page string, data PageData) {
	data.CSRF = csrfToken(r)
	data.Version = s.version
	if kind, msg := s.popFlash(w, r); msg != "" {
		data.FlashKind, data.Flash = kind, msg
	}
	s.render(w, r, "templates/auth_layout.html", page, data)
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, layout, page string, data PageData) {
	if data.Title == "" {
		data.Title = "imap-sync"
	}
	tmpl, err := template.New("layout").Funcs(templateFuncs).ParseFS(
		assets,
		layout,
		"templates/partials/*.html",
		"templates/pages/"+page+".html",
	)
	if err != nil {
		s.log.Error("parse template", "page", page, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "layout", data); err != nil {
		s.log.Error("execute template", "page", page, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

var templateFuncs = template.FuncMap{
	"formatTime": func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).Format("2006-01-02 15:04")
	},
	"formatDate": func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).Format("2006-01-02")
	},
	"humanSize": func(n int64) string {
		if n < 0 {
			n = 0
		}
		const unit = 1024
		if n < unit {
			return fmt.Sprintf("%d B", n)
		}
		div, exp := int64(unit), 0
		for m := n / unit; m >= unit; m /= unit {
			div *= unit
			exp++
		}
		return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
	},
	"plural": func(n int64, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	},
	"lower": strings.ToLower,
	"trim":  strings.TrimSpace,
	"initial": func(s string) string {
		r, _ := utf8.DecodeRuneInString(strings.TrimSpace(s))
		return strings.ToUpper(string(r))
	},
	"hasPrefix": func(s, prefix string) bool {
		return strings.HasPrefix(s, prefix)
	},
	"add": func(a, b int64) int64 { return a + b },
}
