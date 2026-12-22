package ipc_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/davidlockwood/ps5_chat/daemon/internal/ipc"
	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
)

func newTestIPCServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	_ = v.Save(vault.Credentials{
		AccessToken:  "super-secret-access-token",
		RefreshToken: "super-secret-refresh-token",
		NPSSO:        "super-secret-npsso-token",
		ExpiresAt:    time.Now().Add(time.Hour),
	})
	am := psn.NewAuthManager(v, psn.NewHTTPClient(nil), "http://127.0.0.1:1")
	sc := psn.NewSocialClient(am, psn.NewHTTPClient(nil), "http://127.0.0.1:1")
	cc := psn.NewChatClient(am, psn.NewHTTPClient(nil), "http://127.0.0.1:1")
	pw := audio.NewPipeWireBridge(nil)
	ve := voice.NewEngine(voice.EngineConfig{AudioBridge: pw, Signaler: voice.NewStubSignaler()})
	t.Cleanup(func() { _ = ve.Close() })

	secret := "ipc-bearer-secret-xyz"
	srv := ipc.NewServer(ipc.Deps{
		Secret: secret,
		Auth:   am,
		Social: sc,
		Chat:   cc,
		Voice:  ve,
		Audio:  pw,
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, secret
}

func TestIPCRejectsMissingBearerToken(t *testing.T) {
	ts, _ := newTestIPCServer(t)
	resp, err := http.Get(ts.URL + "/state")
	if err != nil {
		t.Fatalf("GET /state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestIPCStateNeverLeaksPSNTokens(t *testing.T) {
	ts, secret := newTestIPCServer(t)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/state", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	for _, secretStr := range []string{"super-secret-access-token", "super-secret-refresh-token", "super-secret-npsso-token"} {
		if strings.Contains(text, secretStr) {
			t.Fatalf("/state leaked secret %q", secretStr)
		}
	}
}

func TestIPCQRStartRefusesWhenAlreadyAuthenticated(t *testing.T) {
	ts, secret := newTestIPCServer(t)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/qr/start", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/qr/start: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want 409 Conflict when already authenticated", resp.StatusCode)
	}
}
