package ipc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const avatarCacheFileName = "avatar_cache.json"

type persistedAvatarCache struct {
	URLs      map[string]string    `json:"urls"`
	CheckedAt map[string]time.Time `json:"checkedAt,omitempty"`
}

func avatarCachePath(settingsDir string) string {
	return filepath.Join(settingsDir, avatarCacheFileName)
}

func loadAvatarCache(settingsDir string) (map[string]string, map[string]time.Time) {
	urls := make(map[string]string)
	checked := make(map[string]time.Time)
	if settingsDir == "" {
		return urls, checked
	}
	raw, err := os.ReadFile(avatarCachePath(settingsDir))
	if err != nil {
		return urls, checked
	}

	var wrapped persistedAvatarCache
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.URLs != nil {
		for k, v := range wrapped.URLs {
			k = strings.ToLower(strings.TrimSpace(k))
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				urls[k] = v
			}
		}
		for k, t := range wrapped.CheckedAt {
			k = strings.ToLower(strings.TrimSpace(k))
			if k != "" && !t.IsZero() {
				checked[k] = t
			}
		}
		return urls, checked
	}

	// Backwards-compatible fallback for v0.1.7 flat map[string]string format.
	var legacy map[string]string
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return urls, checked
	}
	for k, v := range legacy {
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			urls[k] = v
		}
	}
	return urls, checked
}

func saveAvatarCache(settingsDir string, avatars map[string]string, checked map[string]time.Time) {
	if settingsDir == "" || (len(avatars) == 0 && len(checked) == 0) {
		return
	}
	raw, err := json.Marshal(persistedAvatarCache{
		URLs:      avatars,
		CheckedAt: checked,
	})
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
