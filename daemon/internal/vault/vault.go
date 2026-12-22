package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	keyFileName = "vault.key"
	encFileName = "vault.enc"
	keySize     = 32
)

var (
	ErrVaultNotFound  = errors.New("vault: credentials not found")
	ErrVaultCorrupted = errors.New("vault: encrypted credentials corrupted")
)

type Credentials struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	NPSSO        string    `json:"npsso"`
	DeviceID     string    `json:"device_id,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type Vault struct {
	mu  sync.Mutex
	dir string
	key []byte
}

func New(dir string) (*Vault, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("vault: create dir: %w", err)
	}
	v := &Vault{dir: dir}
	if err := v.ensureKey(); err != nil {
		return nil, err
	}
	return v, nil
}

// NewOrRecover opens the vault, purging corrupted key/ciphertext files so the
// daemon starts cleanly in signed-out state instead of crash-looping.
func NewOrRecover(dir string) (*Vault, bool, error) {
	v, err := New(dir)
	if err == nil {
		return v, false, nil
	}
	if !errors.Is(err, ErrVaultCorrupted) {
		return nil, false, err
	}
	for _, name := range []string{encFileName, keyFileName} {
		_ = os.Remove(filepath.Join(dir, name))
	}
	v, err = New(dir)
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

func (v *Vault) keyPath() string { return filepath.Join(v.dir, keyFileName) }
func (v *Vault) encPath() string { return filepath.Join(v.dir, encFileName) }

func (v *Vault) ensureKey() error {
	kp := v.keyPath()
	key, err := os.ReadFile(kp)
	if err == nil {
		if len(key) != keySize {
			return ErrVaultCorrupted
		}
		v.key = key
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("vault: read key: %w", err)
	}

	key = make([]byte, keySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return fmt.Errorf("vault: generate key: %w", err)
	}
	if err := atomicWriteFile(kp, key, 0o600); err != nil {
		return fmt.Errorf("vault: write key: %w", err)
	}
	v.key = key
	return nil
}

func (v *Vault) Save(creds Credentials) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(v.key) != keySize {
		if err := v.ensureKey(); err != nil {
			return err
		}
	}

	plaintext, err := json.Marshal(creds)
	if err != nil {
		return fmt.Errorf("vault: marshal: %w", err)
	}

	block, err := aes.NewCipher(v.key)
	if err != nil {
		return fmt.Errorf("vault: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("vault: gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return fmt.Errorf("vault: nonce: %w", err)
	}
	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	if err := atomicWriteFile(v.encPath(), ciphertext, 0o600); err != nil {
		return fmt.Errorf("vault: write enc: %w", err)
	}
	return nil
}

func (v *Vault) Load() (Credentials, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	data, err := os.ReadFile(v.encPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Credentials{}, ErrVaultNotFound
		}
		return Credentials{}, fmt.Errorf("vault: read enc: %w", err)
	}

	if len(v.key) != keySize {
		if err := v.ensureKey(); err != nil {
			return Credentials{}, err
		}
	}

	block, err := aes.NewCipher(v.key)
	if err != nil {
		return Credentials{}, fmt.Errorf("vault: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return Credentials{}, fmt.Errorf("vault: gcm: %w", err)
	}
	if len(data) < gcm.NonceSize() {
		return Credentials{}, ErrVaultCorrupted
	}

	nonce, ciphertext := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return Credentials{}, ErrVaultCorrupted
	}

	var creds Credentials
	if err := json.Unmarshal(plaintext, &creds); err != nil {
		return Credentials{}, ErrVaultCorrupted
	}
	return creds, nil
}

func (v *Vault) Purge() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	for _, p := range []string{v.encPath(), v.keyPath()} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("vault: remove %s: %w", filepath.Base(p), err)
		}
	}
	v.key = nil
	return nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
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

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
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
