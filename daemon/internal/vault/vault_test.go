package vault_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
)

func TestVaultSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.New(dir)
	if err != nil {
		t.Fatalf("vault.New failed: %v", err)
	}

	want := vault.Credentials{
		AccessToken:  "access-secret-12345",
		RefreshToken: "refresh-secret-67890",
		NPSSO:        "npsso-secret-abcdef",
		ExpiresAt:    time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC),
	}

	if err := v.Save(want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Verify 0600 permissions on key and ciphertext files
	for _, name := range []string{"vault.key", "vault.enc"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("stat %s failed: %v", name, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s mode = %o, want 0600", name, mode)
		}
	}

	// Verify plaintext secrets do not appear in ciphertext
	raw, err := os.ReadFile(filepath.Join(dir, "vault.enc"))
	if err != nil {
		t.Fatalf("read vault.enc failed: %v", err)
	}
	for _, secret := range []string{want.AccessToken, want.RefreshToken, want.NPSSO} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("vault.enc leaked plaintext secret %q", secret)
		}
	}

	// Reload with a fresh Vault instance
	v2, err := vault.New(dir)
	if err != nil {
		t.Fatalf("second vault.New failed: %v", err)
	}
	got, err := v2.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken || got.NPSSO != want.NPSSO || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}

func TestVaultPurgeRemovesFiles(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.New(dir)
	if err != nil {
		t.Fatalf("vault.New failed: %v", err)
	}
	if err := v.Save(vault.Credentials{AccessToken: "tok"}); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if err := v.Purge(); err != nil {
		t.Fatalf("Purge failed: %v", err)
	}
	if _, err := v.Load(); !errors.Is(err, vault.ErrVaultNotFound) {
		t.Fatalf("Load() after Purge err = %v, want ErrVaultNotFound", err)
	}
}

func TestVaultCorruptedFileReturnsErrVaultCorrupted(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.New(dir)
	if err != nil {
		t.Fatalf("vault.New failed: %v", err)
	}
	if err := v.Save(vault.Credentials{AccessToken: "tok", RefreshToken: "ref"}); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	encPath := filepath.Join(dir, "vault.enc")
	raw, err := os.ReadFile(encPath)
	if err != nil {
		t.Fatalf("read vault.enc failed: %v", err)
	}
	raw[len(raw)-1] ^= 0xFF
	if err := os.WriteFile(encPath, raw, 0o600); err != nil {
		t.Fatalf("corrupt vault.enc failed: %v", err)
	}

	if _, err := v.Load(); !errors.Is(err, vault.ErrVaultCorrupted) {
		t.Fatalf("Load() on corrupted file err = %v, want ErrVaultCorrupted", err)
	}
}

func TestVaultRecoverFromCorruptedKeyFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vault.key"), []byte("short-bad-key"), 0o600); err != nil {
		t.Fatalf("write bad key: %v", err)
	}
	v, recovered, err := vault.NewOrRecover(dir)
	if err != nil {
		t.Fatalf("NewOrRecover failed: %v", err)
	}
	if !recovered {
		t.Fatal("expected recovered=true for corrupted vault.key")
	}
	if _, err := v.Load(); !errors.Is(err, vault.ErrVaultNotFound) {
		t.Fatalf("Load() after recovery err = %v, want ErrVaultNotFound", err)
	}
}
