package ipc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const avatarCacheFileName = "avatar_cache.json"

func avatarCachePath(settingsDir string) string {
	return filepath.Join(settingsDir, avatarCacheFileName)
}

func loadAvatarCache(settingsDir string) map[string]string {
	out := make(map[string]string)
	if settingsDir == "" {
		return out
	}
	raw, err := os.ReadFile(avatarCachePath(settingsDir))
	if err != nil {
		return out
	}
	var parsed map[string]string
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return out
	}
	for k, v := range parsed {
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func saveAvatarCache(settingsDir string, avatars map[string]string) {
	if settingsDir == "" || len(avatars) == 0 {
		return
	}
	raw, err := json.Marshal(avatars)
	if err != nil {
		return
	}
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		return
	}
	path := avatarCachePath(settingsDir)
	tmp, err := os.CreateTemp(settingsDir, ".avatar-cache-*")
	if err != nil {
		return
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
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpName, path); err != nil {
		return
	}
	cleanup = false
}

func removeAvatarCache(settingsDir string) {
	if settingsDir == "" {
		return
	}
	_ = os.Remove(avatarCachePath(settingsDir))
}
