// Package syncmgr schedules and coordinates background account syncs.
package syncmgr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/BenGhosti/imap-sync/internal/imapx"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/BenGhosti/imap-sync/internal/zohox"
)

var (
	// ErrConcurrency is returned when the configured parallel sync limit is reached.
	ErrConcurrency = errors.New("sync concurrency limit reached")
	// ErrPaused is returned for disabled accounts.
	ErrPaused = errors.New("account is paused")
)

// Manager owns the running-sync registry and the scheduler.
type Manager struct {
	st          *store.Store
	key         []byte
	dataDir     string
	logger      *slog.Logger
	concurrency int

	mu      sync.Mutex
	ctx     context.Context
	running map[int64]bool
}

// New creates a manager. Call Start to run the scheduler.
func New(st *store.Store, key []byte, dataDir string, logger *slog.Logger, concurrency int) *Manager {
	if concurrency < 1 {
		concurrency = 1
	}
	return &Manager{
		st:          st,
		key:         key,
		dataDir:     dataDir,
		logger:      logger,
		concurrency: concurrency,
		running:     make(map[int64]bool),
	}
}

// Start runs the scheduler until the context is cancelled.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()

	m.checkDue(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.checkDue(ctx)
		}
	}
}

// IsRunning reports whether an account sync is currently in this process.
func (m *Manager) IsRunning(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running[id]
}

// StartAccount starts a sync unless the account is already running, paused or
// the concurrency limit is reached.
func (m *Manager) StartAccount(id int64) (bool, error) {
	m.mu.Lock()
	if m.running[id] {
		m.mu.Unlock()
		return false, nil
	}
	if len(m.running) >= m.concurrency {
		m.mu.Unlock()
		return false, ErrConcurrency
	}
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	// Reserve the slot before the database lookup so two requests cannot race.
	m.running[id] = true
	m.mu.Unlock()

	release := func() {
		m.mu.Lock()
		delete(m.running, id)
		m.mu.Unlock()
	}

	account, err := m.st.AccountByID(ctx, id)
	if err != nil {
		release()
		return false, err
	}
	if account == nil {
		release()
		return false, store.ErrNotFound
	}
	if !account.Enabled {
		release()
		return false, ErrPaused
	}

	go m.run(ctx, account, release)
	return true, nil
}

func (m *Manager) run(ctx context.Context, account *store.Account, release func()) {
	defer release()
	defer func() {
		if rec := recover(); rec != nil {
			m.logger.Error("sync panic", "account", account.ID, "panic", rec)
			_ = m.st.SetAccountSyncStatus(ctx, account.ID, "error", fmt.Sprintf("panic: %v", rec))
		}
	}()

	m.logger.Info("sync started", "account", account.ID, "email", account.Email, "provider", account.Provider)
	start := time.Now()
	var err error
	if account.IsZoho() {
		err = zohox.SyncAccount(ctx, m.st, m.key, account, m.dataDir, m.logger, nil)
	} else {
		err = imapx.SyncAccount(ctx, m.st, m.key, account, m.dataDir, m.logger, nil)
	}
	if err != nil {
		m.logger.Error("sync failed", "account", account.ID, "err", err, "duration", time.Since(start).Round(time.Second))
		return
	}
	m.logger.Info("sync finished", "account", account.ID, "duration", time.Since(start).Round(time.Second))
}

func (m *Manager) checkDue(ctx context.Context) {
	due, err := m.st.DueAccounts(ctx, time.Now().Unix())
	if err != nil {
		m.logger.Warn("query due accounts", "err", err)
		return
	}
	for _, account := range due {
		if ctx.Err() != nil {
			return
		}
		if _, err := m.StartAccount(account.ID); err != nil {
			if errors.Is(err, ErrConcurrency) {
				m.logger.Debug("sync concurrency limit reached; will retry later")
			} else {
				m.logger.Warn("start scheduled sync", "account", account.ID, "err", err)
			}
		}
	}
}
