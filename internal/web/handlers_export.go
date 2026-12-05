package web

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/BenGhosti/imap-sync/internal/export"
)

func (s *Server) handleAccountExportZIP(w http.ResponseWriter, r *http.Request) {
	s.exportAccountZIP(w, r, "mbox")
}

func (s *Server) handleAccountExportEMLZIP(w http.ResponseWriter, r *http.Request) {
	s.exportAccountZIP(w, r, "eml")
}

func (s *Server) exportAccountZIP(w http.ResponseWriter, r *http.Request, format string) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	account, err := s.store.AccountByID(r.Context(), id)
	if err != nil || account == nil {
		http.NotFound(w, r)
		return
	}
	folders, err := s.store.ListFolders(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	name := fmt.Sprintf("%s-%s", export.SanitizeFilename(account.Slug), time.Now().Format("2006-01-02"))
	if format == "eml" {
		name += "-eml"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, name))
	if err := export.WriteAccountZIP(r.Context(), w, s.store, account, folders, format); err != nil {
		s.log.Warn("account export failed", "account", account.ID, "format", format, "err", err)
	}
}

func (s *Server) handleFolderExportMBOX(w http.ResponseWriter, r *http.Request) {
	accountID, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	folderID, err := strconv.ParseInt(r.PathValue("folderID"), 10, 64)
	if err != nil || folderID <= 0 {
		http.NotFound(w, r)
		return
	}
	folder, err := s.store.FolderByID(r.Context(), folderID)
	if err != nil || folder == nil || folder.AccountID != accountID {
		http.NotFound(w, r)
		return
	}
	account, err := s.store.AccountByID(r.Context(), accountID)
	if err != nil || account == nil {
		http.NotFound(w, r)
		return
	}
	messages, err := s.store.ListMessagesForFolder(r.Context(), folder.ID, 0, 0)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	name := fmt.Sprintf("%s-%s-%s.mbox",
		export.SanitizeFilename(account.Slug),
		export.SanitizeFilename(folder.Slug),
		time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/mbox")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	written, skipped, err := export.WriteMBOX(w, messages)
	if err != nil {
		s.log.Warn("mbox export failed", "folder", folder.ID, "err", err)
		return
	}
	if skipped > 0 {
		s.log.Warn("mbox export skipped missing files", "folder", folder.ID, "skipped", skipped)
	}
	s.log.Info("mbox export", "folder", folder.ID, "messages", written, "skipped", skipped)
}
