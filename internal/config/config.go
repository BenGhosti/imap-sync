package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds the runtime configuration derived from environment variables.
type Config struct {
	DataDir         string
	Port            int
	TrustProxy      bool
	SyncConcurrency int
	Debug           bool
}

// Load reads the configuration from the environment and applies defaults.
func Load() (Config, error) {
	c := Config{
		DataDir:         strings.TrimSpace(env("DATA_DIR", "/data")),
		Port:            envInt("PORT", 8080),
		TrustProxy:      envBool("TRUST_PROXY", false),
		SyncConcurrency: envInt("SYNC_CONCURRENCY", 2),
		Debug:           envBool("DEBUG", false),
	}
	if c.DataDir == "" {
		return Config{}, fmt.Errorf("DATA_DIR must not be empty")
	}
	if c.Port < 1 || c.Port > 65535 {
		return Config{}, fmt.Errorf("PORT out of range: %d", c.Port)
	}
	if c.SyncConcurrency < 1 {
		c.SyncConcurrency = 1
	}
	if c.SyncConcurrency > 8 {
		c.SyncConcurrency = 8
	}
	return c, nil
}

// Addr returns the listen address for the HTTP server.
func (c Config) Addr() string { return fmt.Sprintf(":%d", c.Port) }

// DBPath is the SQLite database location.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "imapsync.db") }

// SecretsKeyPath is the AES key protecting IMAP credentials.
func (c Config) SecretsKeyPath() string { return filepath.Join(c.DataDir, "secrets.key") }

// AccountsDir is the root of the Maildir archive.
func (c Config) AccountsDir() string { return filepath.Join(c.DataDir, "accounts") }

// ImportDir is the temporary upload directory.
func (c Config) ImportDir() string { return filepath.Join(c.DataDir, "import") }

// ExportDir is the temporary export directory.
func (c Config) ExportDir() string { return filepath.Join(c.DataDir, "export") }

// LogsDir is the application log directory.
func (c Config) LogsDir() string { return filepath.Join(c.DataDir, "logs") }

// EnsureDirs creates the data directory layout with conservative permissions.
func (c Config) EnsureDirs() error {
	dirs := []string{
		c.DataDir,
		c.AccountsDir(),
		c.ImportDir(),
		c.ExportDir(),
		c.LogsDir(),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}
