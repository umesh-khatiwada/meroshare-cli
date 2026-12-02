// Package session persists the MeroShare session token on disk.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// EnvConfigDir overrides the directory the session file is stored in.
const EnvConfigDir = "MEROSHARE_CONFIG_DIR"

// ErrNoSession is returned by Load when no session is stored.
var ErrNoSession = errors.New("not logged in")

// Session is the persisted login state.
type Session struct {
	Token     string    `json:"token"`
	Username  string    `json:"username"`
	ClientID  int       `json:"clientId"`
	CreatedAt time.Time `json:"createdAt"`
}

// Dir returns the config directory used for the session file.
func Dir() (string, error) {
	if d := os.Getenv(EnvConfigDir); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate config dir: %w", err)
	}
	return filepath.Join(base, "meroshare-cli"), nil
}

func path() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "session.json"), nil
}

// Save writes s with owner-only permissions.
func Save(s *Session) error {
	p, err := path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create config dir: %w", err)
		}
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// CreateTemp makes a uniquely named 0600 file, so concurrent saves
	// (CLI and MCP server) cannot clobber each other's temp file.
	f, err := os.CreateTemp(dir, "session-*.tmp")
	if err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("write session: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	return nil
}

// Load reads the stored session, returning ErrNoSession if there is none.
func Load() (*Session, error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, fmt.Errorf("read session: %w", err)
	}
	var s Session
	if err := json.Unmarshal(b, &s); err != nil || s.Token == "" {
		return nil, ErrNoSession
	}
	return &s, nil
}

// Delete removes the stored session. It is not an error if none exists.
func Delete() error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove session: %w", err)
	}
	return nil
}
