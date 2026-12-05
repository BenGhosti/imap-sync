package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/imapx"
	"github.com/BenGhosti/imap-sync/internal/mailstore"
	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/BenGhosti/imap-sync/internal/syncmgr"
)

type folderOption struct {
	Name       string
	Delimiter  string
	Selectable bool
	Selected   bool
}

type folderPickerData struct {
	Folders   []folderOption
	Error     string
	Selection bool
}

type accountFormData struct {
	IsEdit       bool
	Account      *store.Account
	Username     string
	PasswordSet  bool
	FolderPicker folderPickerData
	Error        string
}

type accountDetailData struct {
	Account *store.Account
	Folders []*store.Folder
	Runs    []*store.SyncRun
	Running bool
	CSRF    string
}

type accountStatusData struct {
	Account *store.Account
	Folders []*store.Folder
	Runs    []*store.SyncRun
	Running bool
	CSRF    string
}

type accountsView struct {
	Accounts []*store.Account
	Running  map[int64]bool
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) handleAccountNew(w http.ResponseWriter, r *http.Request) {
	acct := &store.Account{
		Port:                imapx.DefaultPort("tls"),
		Security:            "tls",
		SyncIntervalMinutes: 60,
		Enabled:             true,
	}
	s.renderApp(w, r, "account_form", PageData{
		Title:  "Add account",
		Active: "accounts",
		Data: accountFormData{
			Account:      acct,
			FolderPicker: folderPickerData{},
		},
	})
}

func (s *Server) handleAccountTest(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	accountID, _ := strconv.ParseInt(r.PostFormValue("account_id"), 10, 64)

	var existing *store.Account
	if accountID > 0 {
		existing, _ = s.store.AccountByID(r.Context(), accountID)
	}
	if existing != nil {
		if username == "" {
			if raw, err := secure.Decrypt(s.key, existing.UsernameEnc); err == nil {
				username = string(raw)
			}
		}
		if password == "" {
			if raw, err := secure.Decrypt(s.key, existing.PasswordEnc); err == nil {
				password = string(raw)
			}
		}
	}

	data := folderPickerData{
		Selection: true,
		Folders:   s.existingFolders(r.Context(), accountID),
	}
	if username == "" || password == "" {
		data.Error = "Enter the IMAP username and password to test the connection."
		s.renderPartial(w, r, "folder_picker", data)
		return
	}

	security := r.PostFormValue("security")
	if security == "" {
		security = "tls"
	}
	port, _ := strconv.Atoi(r.PostFormValue("port"))
	if port <= 0 {
		port = imapx.DefaultPort(security)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	infos, err := imapx.TestConnection(ctx, imapx.Settings{
		Host:     strings.TrimSpace(r.PostFormValue("host")),
		Port:     port,
		Security: security,
		Username: username,
		Password: password,
	})
	if err != nil {
		data.Error = "Connection failed: " + err.Error()
		s.renderPartial(w, r, "folder_picker", data)
		return
	}
	if len(infos) == 0 {
		data.Error = "The server returned no folders."
		s.renderPartial(w, r, "folder_picker", data)
		return
	}

	selected := selectedSet(r.Form["folders"])
	if len(selected) == 0 {
		if existing != nil {
			selected = s.selectedFromFolders(r.Context(), existing.ID)
		} else {
			selected = map[string]bool{"INBOX": true}
		}
	}
	data.Folders = folderOptionsFromInfos(infos, selected)
	data.Selection = true
	s.renderPartial(w, r, "folder_picker", data)
}

func (s *Server) handleAccountCreate(w http.ResponseWriter, r *http.Request) {
	acct, username, password, selected, selection, errMsg := parseAccountForm(r)
	if errMsg == "" && username == "" {
		errMsg = "IMAP username is required."
	}
	if errMsg == "" && password == "" {
		errMsg = "IMAP password is required."
	}
	if errMsg == "" && selection && len(selected) == 0 {
		errMsg = "Select at least one folder."
	}
	if errMsg != "" {
		s.renderAccountFormError(w, r, false, acct, username, false, selected, selection, errMsg)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	infos, err := imapx.TestConnection(ctx, imapx.Settings{
		Host:     acct.Host,
		Port:     acct.Port,
		Security: acct.Security,
		Username: username,
		Password: password,
	})
	if err != nil {
		s.renderAccountFormError(w, r, false, acct, username, false, selected, selection, "Connection failed: "+err.Error())
		return
	}
	if msg := validateFolderSelection(infos, selected, selection); msg != "" {
		s.renderAccountFormError(w, r, false, acct, username, false, selected, selection, msg)
		return
	}

	acct.UsernameEnc, err = secure.Encrypt(s.key, []byte(username))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	acct.PasswordEnc, err = secure.Encrypt(s.key, []byte(password))
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	id, err := s.store.CreateAccount(r.Context(), acct)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	created, err := s.store.AccountByID(r.Context(), id)
	if err != nil || created == nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.saveFolders(r.Context(), created, infos, selected, selection, true); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "success", "Account added. Start the first sync when ready.")
}

func (s *Server) handleAccountEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	acct, err := s.store.AccountByID(r.Context(), id)
	if err != nil || acct == nil {
		http.NotFound(w, r)
		return
	}
	username := ""
	if raw, err := secure.Decrypt(s.key, acct.UsernameEnc); err == nil {
		username = string(raw)
	}
	folders, err := s.store.ListFolders(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	selected := selectedFromFolderList(folders)
	s.renderApp(w, r, "account_form", PageData{
		Title:  "Edit " + acct.Name,
		Active: "accounts",
		Data: accountFormData{
			IsEdit:      true,
			Account:     acct,
			Username:    username,
			PasswordSet: true,
			FolderPicker: folderPickerData{
				Folders:   folderOptionsFromStore(folders, selected),
				Selection: len(folders) > 0,
			},
		},
	})
}

func (s *Server) handleAccountUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	existing, err := s.store.AccountByID(r.Context(), id)
	if err != nil || existing == nil {
		http.NotFound(w, r)
		return
	}
	acct, username, password, selected, selection, errMsg := parseAccountForm(r)
	if username == "" {
		if raw, err := secure.Decrypt(s.key, existing.UsernameEnc); err == nil {
			username = string(raw)
		}
	}
	oldPassword := ""
	if raw, err := secure.Decrypt(s.key, existing.PasswordEnc); err == nil {
		oldPassword = string(raw)
	}
	dialPassword := password
	if dialPassword == "" {
		dialPassword = oldPassword
	}
	if errMsg == "" && selection && len(selected) == 0 {
		errMsg = "Select at least one folder."
	}
	if errMsg == "" && dialPassword == "" {
		errMsg = "IMAP password is required."
	}
	if errMsg == "" && username == "" {
		errMsg = "IMAP username is required."
	}
	if errMsg != "" {
		s.renderAccountFormError(w, r, true, acct, username, true, selected, selection, errMsg)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	infos, err := imapx.TestConnection(ctx, imapx.Settings{
		Host:     acct.Host,
		Port:     acct.Port,
		Security: acct.Security,
		Username: username,
		Password: dialPassword,
	})
	if err != nil {
		s.renderAccountFormError(w, r, true, acct, username, true, selected, selection, "Connection failed: "+err.Error())
		return
	}
	if msg := validateFolderSelection(infos, selected, selection); msg != "" {
		s.renderAccountFormError(w, r, true, acct, username, true, selected, selection, msg)
		return
	}

	acct.ID = existing.ID
	acct.Slug = existing.Slug
	acct.CreatedAt = existing.CreatedAt
	acct.UsernameEnc, err = secure.Encrypt(s.key, []byte(username))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if password == "" {
		acct.PasswordEnc = existing.PasswordEnc
	} else {
		acct.PasswordEnc, err = secure.Encrypt(s.key, []byte(password))
		if err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	if err := s.store.UpdateAccount(r.Context(), acct); err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.saveFolders(r.Context(), acct, infos, selected, selection, false); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "success", "Account updated.")
}

func (s *Server) handleAccountDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	acct, err := s.store.AccountByID(r.Context(), id)
	if err != nil || acct == nil {
		http.NotFound(w, r)
		return
	}
	folders, err := s.store.ListFolders(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	runs, err := s.store.ListSyncRuns(r.Context(), id, 8)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	csrf := csrfToken(r)
	data := accountDetailData{
		Account: acct,
		Folders: folders,
		Runs:    runs,
		Running: s.sync.IsRunning(id),
		CSRF:    csrf,
	}
	s.renderApp(w, r, "account_detail", PageData{
		Title:  acct.Name,
		Active: "accounts",
		Data:   data,
	})
}

func (s *Server) handleAccountStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	acct, err := s.store.AccountByID(r.Context(), id)
	if err != nil || acct == nil {
		http.NotFound(w, r)
		return
	}
	runs, err := s.store.ListSyncRuns(r.Context(), id, 8)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	folders, err := s.store.ListFolders(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderPartial(w, r, "account_status", accountStatusData{
		Account: acct,
		Folders: folders,
		Runs:    runs,
		Running: s.sync.IsRunning(id),
		CSRF:    csrfToken(r),
	})
}

func (s *Server) handleAccountSync(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	started, err := s.sync.StartAccount(id)
	switch {
	case errors.Is(err, syncmgr.ErrConcurrency):
		s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "error", "Another sync is already running. Try again shortly.")
		return
	case errors.Is(err, syncmgr.ErrPaused):
		s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "error", "This account is paused.")
		return
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if !started {
		s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "info", "A sync is already running.")
		return
	}
	s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "success", "Sync started.")
}

func (s *Server) handleAccountDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	acct, err := s.store.AccountByID(r.Context(), id)
	if err != nil || acct == nil {
		http.NotFound(w, r)
		return
	}
	if s.sync.IsRunning(id) {
		s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "error", "Wait for the running sync before deleting the account.")
		return
	}
	if err := s.store.DeleteAccount(r.Context(), id); err != nil {
		s.serverError(w, r, err)
		return
	}
	// #nosec G703 -- path is under DATA_DIR; AccountDir normalises the slug.
	_ = os.RemoveAll(mailstore.AccountDir(s.cfg.DataDir, acct.ID, acct.Slug))
	s.redirectWithFlash(w, r, "/accounts", "success", "Account and local archive deleted.")
}

// --- helpers ---------------------------------------------------------------

func parseAccountForm(r *http.Request) (*store.Account, string, string, map[string]bool, bool, string) {
	_ = r.ParseForm()
	acct := &store.Account{
		Name:                strings.TrimSpace(r.PostFormValue("name")),
		Email:               strings.TrimSpace(r.PostFormValue("email")),
		Host:                strings.TrimSpace(r.PostFormValue("host")),
		Security:            strings.TrimSpace(r.PostFormValue("security")),
		SyncIntervalMinutes: 60,
		Enabled:             r.PostFormValue("enabled") == "1",
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	selected := selectedSet(r.Form["folders"])
	selection := r.PostFormValue("folder_selection") == "1"

	if acct.Security == "" {
		acct.Security = "tls"
	}
	acct.Port = imapx.DefaultPort(acct.Security)
	switch acct.Security {
	case "tls", "starttls", "none":
	default:
		return acct, username, password, selected, selection, "Unknown connection security."
	}
	if acct.Email == "" {
		return acct, username, password, selected, selection, "Email address is required."
	}
	if addr, err := mail.ParseAddress(acct.Email); err != nil || addr.Address != acct.Email {
		return acct, username, password, selected, selection, "Email address is invalid."
	}
	if acct.Name == "" {
		acct.Name = strings.SplitN(acct.Email, "@", 2)[0]
	}
	if acct.Host == "" || strings.ContainsAny(acct.Host, " /\\") {
		return acct, username, password, selected, selection, "IMAP host is invalid."
	}
	port, err := strconv.Atoi(r.PostFormValue("port"))
	if err != nil || port == 0 {
		port = imapx.DefaultPort(acct.Security)
	}
	if port < 1 || port > 65535 {
		return acct, username, password, selected, selection, "IMAP port is invalid."
	}
	acct.Port = port
	if v := r.PostFormValue("sync_interval_minutes"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 10080 {
			return acct, username, password, selected, selection, "Sync interval must be between 5 and 10080 minutes."
		}
		acct.SyncIntervalMinutes = n
	}
	return acct, username, password, selected, selection, ""
}

func (s *Server) saveFolders(ctx context.Context, acct *store.Account, infos []imapx.FolderInfo, selected map[string]bool, selection, applyDefault bool) error {
	firstSelectable := ""
	hasINBOX := false
	for _, info := range infos {
		if !info.Selectable {
			if _, err := s.store.EnsureFolder(ctx, acct.ID, info.Name, info.Delimiter, false); err != nil {
				return err
			}
			continue
		}
		if firstSelectable == "" {
			firstSelectable = info.Name
		}
		if strings.EqualFold(info.Name, "INBOX") {
			hasINBOX = true
		}
		folder, err := s.store.EnsureFolder(ctx, acct.ID, info.Name, info.Delimiter, true)
		if err != nil {
			return err
		}
		if selection {
			if err := s.store.SetFolderSelected(ctx, folder.ID, selected[info.Name]); err != nil {
				return err
			}
		} else if applyDefault {
			if err := s.store.SetFolderSelected(ctx, folder.ID, strings.EqualFold(info.Name, "INBOX")); err != nil {
				return err
			}
		}
	}
	if applyDefault && !hasINBOX && firstSelectable != "" {
		folders, err := s.store.ListFolders(ctx, acct.ID)
		if err != nil {
			return err
		}
		for _, f := range folders {
			if f.Name == firstSelectable {
				if err := s.store.SetFolderSelected(ctx, f.ID, true); err != nil {
					return err
				}
				break
			}
		}
	}
	if selection {
		folders, err := s.store.ListSelectedFolders(ctx, acct.ID)
		if err != nil {
			return err
		}
		if len(folders) == 0 {
			return fmt.Errorf("no folder selected")
		}
	}
	return nil
}

func (s *Server) renderAccountFormError(w http.ResponseWriter, r *http.Request, isEdit bool, acct *store.Account, username string, passwordSet bool, selected map[string]bool, selection bool, msg string) {
	if isEdit {
		acct.ID, _ = strconv.ParseInt(r.PathValue("id"), 10, 64)
	}
	folders := s.folderOptionsForForm(r, acct, selected)
	s.renderApp(w, r, "account_form", PageData{
		Title:  "Account",
		Active: "accounts",
		Data: accountFormData{
			IsEdit:      isEdit,
			Account:     acct,
			Username:    username,
			PasswordSet: passwordSet,
			FolderPicker: folderPickerData{
				Folders:   folders,
				Error:     msg,
				Selection: selection,
			},
			Error: msg,
		},
	})
}

func (s *Server) folderOptionsForForm(r *http.Request, acct *store.Account, selected map[string]bool) []folderOption {
	if acct.ID > 0 {
		if folders, err := s.store.ListFolders(r.Context(), acct.ID); err == nil {
			return folderOptionsFromStore(folders, selected)
		}
	}
	names := make([]folderOption, 0, len(selected))
	for name := range selected {
		names = append(names, folderOption{Name: name, Selectable: true, Selected: true})
	}
	return names
}

func validateFolderSelection(infos []imapx.FolderInfo, selected map[string]bool, selection bool) string {
	selectable := 0
	matched := 0
	for _, info := range infos {
		if !info.Selectable {
			continue
		}
		selectable++
		if selection {
			if selected[info.Name] {
				matched++
			}
		}
	}
	if selectable == 0 {
		return "The server has no selectable folders."
	}
	if selection && matched == 0 {
		return "None of the selected folders exist on the server. Reload the folder list and try again."
	}
	return ""
}

func selectedSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

func selectedFromFolderList(folders []*store.Folder) map[string]bool {
	out := make(map[string]bool, len(folders))
	for _, f := range folders {
		if f.Selected {
			out[f.Name] = true
		}
	}
	return out
}

func folderOptionsFromStore(folders []*store.Folder, selected map[string]bool) []folderOption {
	out := make([]folderOption, 0, len(folders))
	for _, f := range folders {
		out = append(out, folderOption{
			Name:       f.Name,
			Delimiter:  f.Delimiter,
			Selectable: f.Selectable,
			Selected:   selected[f.Name],
		})
	}
	return out
}

func folderOptionsFromInfos(infos []imapx.FolderInfo, selected map[string]bool) []folderOption {
	out := make([]folderOption, 0, len(infos))
	for _, info := range infos {
		out = append(out, folderOption{
			Name:       info.Name,
			Delimiter:  info.Delimiter,
			Selectable: info.Selectable,
			Selected:   selected[info.Name],
		})
	}
	return out
}

func (s *Server) existingFolders(ctx context.Context, accountID int64) []folderOption {
	if accountID <= 0 {
		return nil
	}
	folders, err := s.store.ListFolders(ctx, accountID)
	if err != nil {
		return nil
	}
	return folderOptionsFromStore(folders, selectedFromFolderList(folders))
}

func (s *Server) selectedFromFolders(ctx context.Context, accountID int64) map[string]bool {
	folders, err := s.store.ListFolders(ctx, accountID)
	if err != nil {
		return nil
	}
	return selectedFromFolderList(folders)
}
