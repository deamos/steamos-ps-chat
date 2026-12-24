package psn

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const SettingsFileName = "settings.json"

type SettingsFile struct {
	NPSSO        string `json:"npsso"`
	Disconnected bool   `json:"disconnected,omitempty"`
	LoggedOut    bool   `json:"loggedOut,omitempty"`
	PartySounds  *bool  `json:"partySounds,omitempty"`
}

func (s SettingsFile) PartySoundsEnabled() bool {
	if s.PartySounds == nil {
		return true
	}
	return *s.PartySounds
}

func SettingsFilePath(dir string) string {
	return filepath.Join(dir, SettingsFileName)
}

func ReadSettingsFile(dir string) (SettingsFile, error) {
	if dir == "" {
		return SettingsFile{}, nil
	}
	raw, err := os.ReadFile(SettingsFilePath(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SettingsFile{}, nil
		}
		return SettingsFile{}, err
	}
	var cfg SettingsFile
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return SettingsFile{}, err
	}
	return cfg, nil
}

func UpdateSettingsFile(dir string, mutate func(*SettingsFile)) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	cfg, _ := ReadSettingsFile(dir)
	if mutate != nil {
		mutate(&cfg)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := SettingsFilePath(dir)
	tmp, err := os.CreateTemp(dir, ".settings-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func WriteSettingsTemplate(dir, npsso string) error {
	return UpdateSettingsFile(dir, func(cfg *SettingsFile) {
		cfg.NPSSO = npsso
	})
}

// TryAuthFromSettingsFile ensures <dir>/settings.json exists and, if it contains
// a non-empty "npsso" token that differs from the currently active session,
// exchanges it via Sony OAuth and saves tokens into the encrypted vault.
func (a *AuthManager) TryAuthFromSettingsFile(ctx context.Context, dir string) (bool, error) {
	if dir == "" {
		return false, nil
	}
	path := SettingsFilePath(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = WriteSettingsTemplate(dir, "")
			return false, nil
		}
		return false, err
	}

	var cfg SettingsFile
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return false, nil
	}
	if cfg.Disconnected {
		return false, nil
	}
	npsso := strings.TrimSpace(cfg.NPSSO)
	if npsso == "" {
		return false, nil
	}

	a.mu.Lock()
	alreadyUsing := a.cached != nil && a.cached.NPSSO == npsso && a.cached.RefreshToken != ""
	a.mu.Unlock()
	if alreadyUsing {
		return true, nil
	}

	if _, err := a.ExchangeNPSSO(ctx, npsso); err != nil {
		return false, err
	}
	_ = UpdateSettingsFile(dir, func(c *SettingsFile) {
		c.LoggedOut = false
		c.Disconnected = false
	})
	return true, nil
}
