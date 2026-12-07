package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/BenGhosti/imap-sync/internal/transfer"
)

type folderChoice struct {
	FolderID  int64
	AccountID int64
	Label     string
}

type transferPageData struct {
	SourceChoices  []folderChoice
	Accounts       []*store.Account
	TargetAccounts []*store.Account
	TargetFolders  []string
	Jobs           []*store.Job
	Error          string
}

type transferJobPayload struct {
	Request     transfer.Request `json:"request"`
	SourceLabel string           `json:"source_label"`
	TargetLabel string           `json:"target_label"`
}

type transferJobView struct {
	Job         *store.Job
	Payload     transferJobPayload
	Result      *transfer.Result
	Progress    int
	CSRF        string
	SourceLabel string
	TargetLabel string
}

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	data, err := s.buildTransferPageData(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderApp(w, r, "transfer", PageData{
		Title:  "Transfer",
		Active: "transfer",
		Data:   data,
	})
}

func (s *Server) handleTransferCreate(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	sourceID, _ := strconv.ParseInt(r.PostFormValue("source"), 10, 64)
	targetAccountID, _ := strconv.ParseInt(r.PostFormValue("target_account"), 10, 64)
	targetFolder := strings.TrimSpace(r.PostFormValue("target_folder"))
	dryRun := r.PostFormValue("dry_run") == "1"
	createFolder := r.PostFormValue("create_folder") == "1"

	fail := func(msg string) {
		s.redirectWithFlash(w, r, "/transfer", "error", msg)
	}
	if sourceID <= 0 || targetAccountID <= 0 || targetFolder == "" {
		fail("Select a source folder, a target account and a target folder.")
		return
	}
	since, err := parseDateParam(r.PostFormValue("since"), false)
	if err != nil {
		fail("Invalid 'since' date.")
		return
	}
	until, err := parseDateParam(r.PostFormValue("until"), true)
	if err != nil {
		fail("Invalid 'until' date.")
		return
	}
	if since > 0 && until > 0 && until < since {
		fail("The 'until' date is before the 'since' date.")
		return
	}

	sourceFolder, err := s.store.FolderByID(r.Context(), sourceID)
	if err != nil || sourceFolder == nil {
		fail("Source folder not found.")
		return
	}
	targetAccount, err := s.store.AccountByID(r.Context(), targetAccountID)
	if err != nil || targetAccount == nil {
		fail("Target account not found.")
		return
	}
	if targetAccount.IsZoho() {
		fail("The target account uses the Zoho API. Transfers need an IMAP target; configure the destination as an IMAP account.")
		return
	}
	if sourceFolder.AccountID == targetAccountID && strings.EqualFold(sourceFolder.Name, targetFolder) {
		fail("Source and target are the same folder.")
		return
	}
	sourceAccount, _ := s.store.AccountByID(r.Context(), sourceFolder.AccountID)
	sourceLabel := sourceFolder.Name
	if sourceAccount != nil {
		sourceLabel = sourceAccount.Name + " / " + sourceFolder.Name
	}
	targetLabel := targetAccount.Name + " / " + targetFolder

	select {
	case s.transferSem <- struct{}{}:
	default:
		fail("A transfer is already running. Wait for it to finish.")
		return
	}

	payload := transferJobPayload{
		Request: transfer.Request{
			SourceFolderID:  sourceFolder.ID,
			TargetAccountID: targetAccount.ID,
			TargetFolder:    targetFolder,
			Since:           since,
			Until:           until,
			DryRun:          dryRun,
			CreateFolder:    createFolder,
		},
		SourceLabel: sourceLabel,
		TargetLabel: targetLabel,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		<-s.transferSem
		s.serverError(w, r, err)
		return
	}
	jobID, err := s.store.CreateJob(r.Context(), "transfer", string(raw))
	if err != nil {
		<-s.transferSem
		s.serverError(w, r, err)
		return
	}
	_ = s.store.StartJob(r.Context(), jobID)
	// #nosec G118 -- the transfer job must outlive the HTTP request.
	go s.runTransferJob(jobID, payload)
	http.Redirect(w, r, fmt.Sprintf("/transfer/%d", jobID), http.StatusSeeOther)
}

func (s *Server) handleTransferJob(w http.ResponseWriter, r *http.Request) {
	view, ok := s.loadTransferJob(w, r)
	if !ok {
		return
	}
	s.renderApp(w, r, "transfer_job", PageData{
		Title:  fmt.Sprintf("Transfer #%d", view.Job.ID),
		Active: "transfer",
		Data:   view,
	})
}

func (s *Server) handleTransferStatus(w http.ResponseWriter, r *http.Request) {
	view, ok := s.loadTransferJob(w, r)
	if !ok {
		return
	}
	s.renderPartial(w, r, "transfer_status", view)
}

func (s *Server) loadTransferJob(w http.ResponseWriter, r *http.Request) (transferJobView, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return transferJobView{}, false
	}
	job, err := s.store.JobByID(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return transferJobView{}, false
	}
	if job == nil {
		http.NotFound(w, r)
		return transferJobView{}, false
	}
	var payload transferJobPayload
	_ = json.Unmarshal([]byte(job.Payload), &payload)
	view := transferJobView{
		Job:         job,
		Payload:     payload,
		CSRF:        csrfToken(r),
		SourceLabel: payload.SourceLabel,
		TargetLabel: payload.TargetLabel,
	}
	if job.Result != "" {
		var result transfer.Result
		if err := json.Unmarshal([]byte(job.Result), &result); err == nil {
			view.Result = &result
		}
	}
	if job.Total > 0 {
		view.Progress = int(job.Progress * 100 / job.Total)
		if view.Progress > 100 {
			view.Progress = 100
		}
		if view.Progress < 0 {
			view.Progress = 0
		}
	}
	return view, true
}

func (s *Server) runTransferJob(jobID int64, payload transferJobPayload) {
	defer func() { <-s.transferSem }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()

	lastUpdate := time.Time{}
	progress := func(done, total int) {
		if time.Since(lastUpdate) >= 500*time.Millisecond || done == total {
			_ = s.store.UpdateJobProgress(ctx, jobID, int64(done), int64(total))
			lastUpdate = time.Now()
		}
	}
	result, err := transfer.Run(ctx, s.store, s.key, payload.Request, s.log, progress)
	if err != nil {
		_ = s.store.FinishJob(context.WithoutCancel(ctx), jobID, "error", "", err.Error())
		return
	}
	raw, _ := json.Marshal(result)
	status, errMsg := "done", ""
	if result.Failed > 0 {
		status = "error"
		errMsg = fmt.Sprintf("%d message(s) failed", result.Failed)
	}
	_ = s.store.FinishJob(context.WithoutCancel(ctx), jobID, status, string(raw), errMsg)
}

func (s *Server) buildTransferPageData(ctx context.Context) (transferPageData, error) {
	accounts, err := s.store.ListAccounts(ctx)
	if err != nil {
		return transferPageData{}, err
	}
	jobs, err := s.store.ListJobs(ctx, "transfer", 10)
	if err != nil {
		return transferPageData{}, err
	}
	data := transferPageData{Accounts: accounts, Jobs: jobs}
	for _, account := range accounts {
		if !account.IsZoho() {
			data.TargetAccounts = append(data.TargetAccounts, account)
		}
	}
	folderNames := make(map[string]bool)
	for _, account := range accounts {
		folders, err := s.store.ListFolders(ctx, account.ID)
		if err != nil {
			return transferPageData{}, err
		}
		for _, folder := range folders {
			data.SourceChoices = append(data.SourceChoices, folderChoice{
				FolderID:  folder.ID,
				AccountID: account.ID,
				Label:     account.Name + " / " + folder.Name,
			})
			folderNames[folder.Name] = true
		}
	}
	for name := range folderNames {
		data.TargetFolders = append(data.TargetFolders, name)
	}
	sortStrings(data.TargetFolders)
	return data, nil
}

func parseDateParam(value string, endOfDay bool) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	t, err := time.ParseInLocation("2006-01-02", value, time.Local)
	if err != nil {
		return 0, err
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Second)
	}
	return t.Unix(), nil
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && strings.ToLower(values[j]) < strings.ToLower(values[j-1]); j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
