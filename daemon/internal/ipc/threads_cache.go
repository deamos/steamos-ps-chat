package ipc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
)

const threadsCacheFileName = "threads_cache.json"

type persistedThreadsCache struct {
	Threads             []psn.ChatThread `json:"threads"`
	CachedAt            time.Time        `json:"cachedAt"`
	ThreadsBackoffUntil time.Time        `json:"threadsBackoffUntil,omitempty"`
	ThreadsBackoffStep  int              `json:"threadsBackoffStep,omitempty"`
}

func threadsCachePath(settingsDir string) string {
	return filepath.Join(settingsDir, threadsCacheFileName)
}

func loadThreadsCache(settingsDir string) (persistedThreadsCache, bool) {
	if settingsDir == "" {
		return persistedThreadsCache{}, false
	}
	raw, err := os.ReadFile(threadsCachePath(settingsDir))
	if err != nil {
		return persistedThreadsCache{}, false
	}
	var c persistedThreadsCache
	if err := json.Unmarshal(raw, &c); err != nil {
		return persistedThreadsCache{}, false
	}
	return c, true
}

func saveThreadsCache(settingsDir string, c persistedThreadsCache) {
	if settingsDir == "" {
		return
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return
	}
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		return
	}
	path := threadsCachePath(settingsDir)
	tmp, err := os.CreateTemp(settingsDir, ".threads-cache-*")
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

func removeThreadsCache(settingsDir string) {
	if settingsDir == "" {
		return
	}
	_ = os.Remove(threadsCachePath(settingsDir))
}
