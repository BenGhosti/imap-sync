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
	"github.com/BenGhosti/imap-sync/internal/zohox"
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
	IsEdit        bool
	Account       *store.Account
	Username      string
	PasswordSet   bool
	ZohoClientID  string
	ZohoSecretSet bool
	ZohoTokenSet  bool
	DataCenters   []string
	FolderPicker  folderPickerData
	Error         string
}

// parsedAccountForm is the validated result of one account form submission.
type parsedAccountForm struct {
	Account       *store.Account
	Username      string
	Password      string
	ZohoCreds     zohox.Credentials
	ZohoDC        string
	ZohoAccountID string
	Selected      map[string]bool
	Selection     bool
	ErrMsg        string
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
	provider := store.ProviderIMAP
	if r.URL.Query().Get("provider") == store.ProviderZoho {
		provider = store.ProviderZoho
	}
	acct := &store.Account{
		Provider:            provider,
		Port:                imapx.DefaultPort("tls"),
		Security:            "tls",
		ZohoDC:              "eu",
		SyncIntervalMinutes: 60,
		Enabled:             true,
	}
	s.renderApp(w, r, "account_form", PageData{
		Title:  "Add account",
		Active: "accounts",
		Data: accountFormData{
			Account:      acct,
			DataCenters:  zohox.DataCenters(),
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
	if r.PostFormValue("provider") == store.ProviderZoho {
		s.testZohoAccount(w, r, existing)
		return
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

// testZohoAccount validates Zoho credentials from the form (or the stored
// ones) and returns the folder list as an HTMX partial.
func (s *Server) testZohoAccount(w http.ResponseWriter, r *http.Request, existing *store.Account) {
	_ = r.ParseForm()
	dc := strings.ToLower(strings.TrimSpace(r.PostFormValue("zoho_dc")))
	if dc == "" {
		dc = "eu"
	}
	creds := zohox.Credentials{
		ClientID:     strings.TrimSpace(r.PostFormValue("zoho_client_id")),
		ClientSecret: strings.TrimSpace(r.PostFormValue("zoho_client_secret")),
		RefreshToken: strings.TrimSpace(r.PostFormValue("zoho_refresh_token")),
	}
	var existingID int64
	if existing != nil {
		existingID = existing.ID
		if existing.IsZoho() {
			if stored, err := zohox.OpenCredentials(s.key, existing.SecretEnc); err == nil {
				if creds.ClientID == "" {
					creds.ClientID = stored.ClientID
				}
				if creds.ClientSecret == "" {
					creds.ClientSecret = stored.ClientSecret
				}
				if creds.RefreshToken == "" {
					creds.RefreshToken = stored.RefreshToken
				}
			}
		}
	}

	data := folderPickerData{
		Selection: true,
		Folders:   s.existingFolders(r.Context(), existingID),
	}
	if creds.ClientID == "" || creds.ClientSecret == "" || creds.RefreshToken == "" {
		data.Error = "Enter the Zoho client id, client secret and refresh token to test the connection."
		s.renderPartial(w, r, "folder_picker", data)
		return
	}

	_, folders, err := zohox.TestConnection(r.Context(), dc, creds)
	if err != nil {
		data.Error = "Zoho connection failed: " + err.Error()
		s.renderPartial(w, r, "folder_picker", data)
		return
	}
	if len(folders) == 0 {
		data.Error = "Zoho returned no folders for this account."
		s.renderPartial(w, r, "folder_picker", data)
		return
	}

	selected := selectedSet(r.Form["folders"])
	if len(selected) == 0 {
		if existing != nil {
			selected = s.selectedFromFolders(r.Context(), existing.ID)
		} else {
			selected = defaultZohoSelection(folders)
		}
	}
	data.Folders = folderOptionsFromInfos(zohoFolderInfos(folders), selected)
	s.renderPartial(w, r, "folder_picker", data)
}

func (s *Server) handleAccountCreate(w http.ResponseWriter, r *http.Request) {
	p := parseAccountForm(r)
	if p.ErrMsg == "" && p.Selection && len(p.Selected) == 0 {
		p.ErrMsg = "Select at least one folder."
	}
	if p.ErrMsg != "" {
		s.renderAccountFormError(w, r, false, p, p.ZohoCreds.ClientSecret != "", p.ZohoCreds.RefreshToken != "", p.ErrMsg)
		return
	}
	if p.Account.IsZoho() {
		s.createZohoAccount(w, r, p)
		return
	}
	if p.Username == "" {
		s.renderAccountFormError(w, r, false, p, false, false, "IMAP username is required.")
		return
	}
	if p.Password == "" {
		s.renderAccountFormError(w, r, false, p, false, false, "IMAP password is required.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	infos, err := imapx.TestConnection(ctx, imapx.Settings{
		Host:     p.Account.Host,
		Port:     p.Account.Port,
		Security: p.Account.Security,
		Username: p.Username,
		Password: p.Password,
	})
	if err != nil {
		s.renderAccountFormError(w, r, false, p, false, false, "Connection failed: "+err.Error())
		return
	}
	if msg := validateFolderSelection(infos, p.Selected, p.Selection); msg != "" {
		s.renderAccountFormError(w, r, false, p, false, false, msg)
		return
	}

	p.Account.UsernameEnc, err = secure.Encrypt(s.key, []byte(p.Username))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	p.Account.PasswordEnc, err = secure.Encrypt(s.key, []byte(p.Password))
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	id, err := s.store.CreateAccount(r.Context(), p.Account)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	created, err := s.store.AccountByID(r.Context(), id)
	if err != nil || created == nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.saveFolders(r.Context(), created, infos, p.Selected, p.Selection, true); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "success", "Account added. Start the first sync when ready.")
}

func (s *Server) createZohoAccount(w http.ResponseWriter, r *http.Request, p parsedAccountForm) {
	fail := func(msg string) {
		s.renderAccountFormError(w, r, false, p, p.ZohoCreds.ClientSecret != "", p.ZohoCreds.RefreshToken != "", msg)
	}
	if p.ZohoCreds.ClientID == "" || p.ZohoCreds.ClientSecret == "" || p.ZohoCreds.RefreshToken == "" {
		fail("Zoho client id, client secret and refresh token are required.")
		return
	}

	zohoAccountID, folders, err := zohox.TestConnection(r.Context(), p.ZohoDC, p.ZohoCreds)
	if err != nil {
		fail("Zoho connection failed: " + err.Error())
		return
	}
	infos := zohoFolderInfos(folders)
	if msg := validateFolderSelection(infos, p.Selected, p.Selection); msg != "" {
		fail(msg)
		return
	}

	sealed, err := zohox.SealCredentials(s.key, p.ZohoCreds)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	usernameEnc, err := secure.Encrypt(s.key, []byte(p.Account.Email))
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	p.Account.Provider = store.ProviderZoho
	p.Account.ZohoDC = p.ZohoDC
	p.Account.ZohoAccountID = zohoAccountID
	p.Account.SecretEnc = sealed
	p.Account.UsernameEnc = usernameEnc
	p.Account.PasswordEnc = []byte{}
	p.Account.Host = "mail.zoho." + p.ZohoDC
	p.Account.Port = 443
	p.Account.Security = "tls"

	id, err := s.store.CreateAccount(r.Context(), p.Account)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	created, err := s.store.AccountByID(r.Context(), id)
	if err != nil || created == nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.saveFolders(r.Context(), created, infos, p.Selected, p.Selection, true); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", id), "success", "Zoho account added. Start the first sync when ready.")
}

func (s *Server) updateZohoAccount(w http.ResponseWriter, r *http.Request, p parsedAccountForm, existing *store.Account) {
	creds, _ := zohox.OpenCredentials(s.key, existing.SecretEnc)
	if p.ZohoCreds.ClientID != "" {
		creds.ClientID = p.ZohoCreds.ClientID
	}
	if p.ZohoCreds.ClientSecret != "" {
		creds.ClientSecret = p.ZohoCreds.ClientSecret
	}
	if p.ZohoCreds.RefreshToken != "" {
		creds.RefreshToken = p.ZohoCreds.RefreshToken
	}

	fail := func(msg string) {
		s.renderAccountFormError(w, r, true, p, creds.ClientSecret != "", creds.RefreshToken != "", msg)
	}
	if creds.ClientID == "" || creds.ClientSecret == "" || creds.RefreshToken == "" {
		fail("Zoho client id, client secret and refresh token are required.")
		return
	}

	zohoAccountID, folders, err := zohox.TestConnection(r.Context(), p.ZohoDC, creds)
	if err != nil {
		fail("Zoho connection failed: " + err.Error())
		return
	}
	infos := zohoFolderInfos(folders)
	if msg := validateFolderSelection(infos, p.Selected, p.Selection); msg != "" {
		fail(msg)
		return
	}

	sealed, err := zohox.SealCredentials(s.key, creds)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	p.Account.ID = existing.ID
	p.Account.Slug = existing.Slug
	p.Account.CreatedAt = existing.CreatedAt
	p.Account.Provider = store.ProviderZoho
	p.Account.ZohoDC = p.ZohoDC
	p.Account.ZohoAccountID = zohoAccountID
	p.Account.SecretEnc = sealed
	p.Account.UsernameEnc = existing.UsernameEnc
	p.Account.PasswordEnc = existing.PasswordEnc
	p.Account.Host = "mail.zoho." + p.ZohoDC
	p.Account.Port = 443
	p.Account.Security = "tls"

	if err := s.store.UpdateAccount(r.Context(), p.Account); err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.saveFolders(r.Context(), p.Account, infos, p.Selected, p.Selection, false); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.redirectWithFlash(w, r, fmt.Sprintf("/accounts/%d", existing.ID), "success", "Account updated.")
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
	passwordSet := false
	zohoClientID := ""
	zohoSecretSet := false
	zohoTokenSet := false
	if acct.IsZoho() {
		if creds, err := zohox.OpenCredentials(s.key, acct.SecretEnc); err == nil {
			zohoClientID = creds.ClientID
			zohoSecretSet = creds.ClientSecret != ""
			zohoTokenSet = creds.RefreshToken != ""
		}
	} else if raw, err := secure.Decrypt(s.key, acct.UsernameEnc); err == nil {
		username = string(raw)
		passwordSet = true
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
			IsEdit:        true,
			Account:       acct,
			Username:      username,
			PasswordSet:   passwordSet,
			ZohoClientID:  zohoClientID,
			ZohoSecretSet: zohoSecretSet,
			ZohoTokenSet:  zohoTokenSet,
			DataCenters:   zohox.DataCenters(),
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

	p := parseAccountForm(r)
	if p.Account.Provider != existing.Provider {
		p.ErrMsg = "The source type cannot be changed. Create a new account instead."
	}
	if p.ErrMsg == "" && p.Selection && len(p.Selected) == 0 {
		p.ErrMsg = "Select at least one folder."
	}
	if p.ErrMsg != "" {
		s.renderAccountFormError(w, r, true, p, false, false, p.ErrMsg)
		return
	}

	if existing.IsZoho() {
		s.updateZohoAccount(w, r, p, existing)
		return
	}

	if p.Username == "" {
		if raw, err := secure.Decrypt(s.key, existing.UsernameEnc); err == nil {
			p.Username = string(raw)
		}
	}
	oldPassword := ""
	if raw, err := secure.Decrypt(s.key, existing.PasswordEnc); err == nil {
		oldPassword = string(raw)
	}
	dialPassword := p.Password
	if dialPassword == "" {
		dialPassword = oldPassword
	}
	if dialPassword == "" {
		s.renderAccountFormError(w, r, true, p, true, false, "IMAP password is required.")
		return
	}
	if p.Username == "" {
		s.renderAccountFormError(w, r, true, p, true, false, "IMAP username is required.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	infos, err := imapx.TestConnection(ctx, imapx.Settings{
		Host:     p.Account.Host,
		Port:     p.Account.Port,
		Security: p.Account.Security,
		Username: p.Username,
		Password: dialPassword,
	})
	if err != nil {
		s.renderAccountFormError(w, r, true, p, true, false, "Connection failed: "+err.Error())
		return
	}
	if msg := validateFolderSelection(infos, p.Selected, p.Selection); msg != "" {
		s.renderAccountFormError(w, r, true, p, true, false, msg)
		return
	}

	p.Account.ID = existing.ID
	p.Account.Slug = existing.Slug
	p.Account.CreatedAt = existing.CreatedAt
	p.Account.Provider = store.ProviderIMAP
	p.Account.SecretEnc = existing.SecretEnc
	p.Account.ZohoDC = existing.ZohoDC
	p.Account.ZohoAccountID = existing.ZohoAccountID
	p.Account.UsernameEnc, err = secure.Encrypt(s.key, []byte(p.Username))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if p.Password == "" {
		p.Account.PasswordEnc = existing.PasswordEnc
	} else {
		p.Account.PasswordEnc, err = secure.Encrypt(s.key, []byte(p.Password))
		if err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	if err := s.store.UpdateAccount(r.Context(), p.Account); err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.saveFolders(r.Context(), p.Account, infos, p.Selected, p.Selection, false); err != nil {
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

func parseAccountForm(r *http.Request) parsedAccountForm {
	_ = r.ParseForm()
	p := parsedAccountForm{
		Account: &store.Account{
			Name:                strings.TrimSpace(r.PostFormValue("name")),
			Email:               strings.TrimSpace(r.PostFormValue("email")),
			Provider:            strings.ToLower(strings.TrimSpace(r.PostFormValue("provider"))),
			Host:                strings.TrimSpace(r.PostFormValue("host")),
			Security:            strings.TrimSpace(r.PostFormValue("security")),
			SyncIntervalMinutes: 60,
			Enabled:             r.PostFormValue("enabled") == "1",
		},
		Username: strings.TrimSpace(r.PostFormValue("username")),
		Password: r.PostFormValue("password"),
		ZohoDC:   strings.ToLower(strings.TrimSpace(r.PostFormValue("zoho_dc"))),
		ZohoCreds: zohox.Credentials{
			ClientID:     strings.TrimSpace(r.PostFormValue("zoho_client_id")),
			ClientSecret: strings.TrimSpace(r.PostFormValue("zoho_client_secret")),
			RefreshToken: strings.TrimSpace(r.PostFormValue("zoho_refresh_token")),
		},
		ZohoAccountID: strings.TrimSpace(r.PostFormValue("zoho_account_id")),
		Selected:      selectedSet(r.Form["folders"]),
		Selection:     r.PostFormValue("folder_selection") == "1",
	}
	if p.Account.Provider != store.ProviderZoho {
		p.Account.Provider = store.ProviderIMAP
	}
	if p.Account.Security == "" {
		p.Account.Security = "tls"
	}
	if p.Account.Email == "" {
		p.ErrMsg = "Email address is required."
		return p
	}
	if addr, err := mail.ParseAddress(p.Account.Email); err != nil || addr.Address != p.Account.Email {
		p.ErrMsg = "Email address is invalid."
		return p
	}
	if p.Account.Name == "" {
		p.Account.Name = strings.SplitN(p.Account.Email, "@", 2)[0]
	}
	if v := r.PostFormValue("sync_interval_minutes"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 10080 {
			p.ErrMsg = "Sync interval must be between 5 and 10080 minutes."
			return p
		}
		p.Account.SyncIntervalMinutes = n
	}

	if p.Account.IsZoho() {
		if p.ZohoDC == "" {
			p.ZohoDC = "eu"
		}
		if !zohox.ValidDC(p.ZohoDC) {
			p.ErrMsg = "Unknown Zoho data centre."
			return p
		}
		p.Account.ZohoDC = p.ZohoDC
		p.Account.Host = "mail.zoho." + p.ZohoDC
		p.Account.Port = 443
		p.Account.Security = "tls"
		return p
	}

	switch p.Account.Security {
	case "tls", "starttls", "none":
	default:
		p.ErrMsg = "Unknown connection security."
		return p
	}
	if p.Account.Host == "" || strings.ContainsAny(p.Account.Host, " /\\") {
		p.ErrMsg = "IMAP host is invalid."
		return p
	}
	port, err := strconv.Atoi(r.PostFormValue("port"))
	if err != nil || port == 0 {
		port = imapx.DefaultPort(p.Account.Security)
	}
	if port < 1 || port > 65535 {
		p.ErrMsg = "IMAP port is invalid."
		return p
	}
	p.Account.Port = port
	return p
}

func zohoFolderInfos(folders []zohox.Folder) []imapx.FolderInfo {
	out := make([]imapx.FolderInfo, 0, len(folders))
	for _, f := range folders {
		out = append(out, imapx.FolderInfo{Name: f.Name, Delimiter: "/", Selectable: true})
	}
	return out
}

func defaultZohoSelection(folders []zohox.Folder) map[string]bool {
	out := make(map[string]bool, 1)
	for _, f := range folders {
		if strings.EqualFold(f.Name, "Inbox") {
			out[f.Name] = true
			return out
		}
	}
	if len(folders) > 0 {
		out[folders[0].Name] = true
	}
	return out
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

func (s *Server) renderAccountFormError(w http.ResponseWriter, r *http.Request, isEdit bool, p parsedAccountForm, secretSet, tokenSet bool, msg string) {
	acct := p.Account
	if isEdit {
		acct.ID, _ = strconv.ParseInt(r.PathValue("id"), 10, 64)
	}
	folders := s.folderOptionsForForm(r, acct, p.Selected)
	s.renderApp(w, r, "account_form", PageData{
		Title:  "Account",
		Active: "accounts",
		Data: accountFormData{
			IsEdit:        isEdit,
			Account:       acct,
			Username:      p.Username,
			PasswordSet:   isEdit && !acct.IsZoho(),
			ZohoClientID:  p.ZohoCreds.ClientID,
			ZohoSecretSet: secretSet,
			ZohoTokenSet:  tokenSet,
			DataCenters:   zohox.DataCenters(),
			FolderPicker: folderPickerData{
				Folders:   folders,
				Error:     msg,
				Selection: p.Selection,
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
