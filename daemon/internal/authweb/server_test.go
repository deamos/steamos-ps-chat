package authweb_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/authweb"
)

func TestQRAuthServerAcceptsValidNonceAndAutoShutsDown(t *testing.T) {
	gotCh := make(chan string, 1)
	srv, info, err := authweb.Start(authweb.Config{
		ListenAddr: "127.0.0.1:0",
		Timeout:    5 * time.Second,
		OnNPSSO: func(ctx context.Context, npsso string) error {
			gotCh <- npsso
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	// GET / without token must be rejected so LAN peers cannot scrape nonce
	getNoTok, err := http.Get(info.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	getNoTok.Body.Close()
	if getNoTok.StatusCode != http.StatusForbidden {
		t.Fatalf("GET / without token status = %d, want 403", getNoTok.StatusCode)
	}

	form := url.Values{"nonce": {info.Nonce}, "npsso": {"valid-64-char-npsso"}}
	resp, err := http.Post(info.URL+"/submit", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("POST /submit: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	select {
	case got := <-gotCh:
		if got != "valid-64-char-npsso" {
			t.Fatalf("npsso = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("callback did not fire")
	}

	// Verify auto-shutdown happens quickly
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !srv.Active() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected authweb server to auto-shutdown after successful submission")
}

func TestQRAuthServerRejectsBadNonceAndTimeout(t *testing.T) {
	called := false
	srv, info, err := authweb.Start(authweb.Config{
		ListenAddr: "127.0.0.1:0",
		Timeout:    80 * time.Millisecond,
		OnNPSSO: func(ctx context.Context, npsso string) error {
			called = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	badForm := url.Values{"nonce": {"wrong-nonce"}, "npsso": {"steal-attempt"}}
	resp, err := http.Post(info.URL+"/submit", "application/x-www-form-urlencoded", strings.NewReader(badForm.Encode()))
	if err != nil {
		t.Fatalf("POST /submit: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad nonce status = %d, want 403", resp.StatusCode)
	}
	if called {
		t.Fatal("OnNPSSO should not be called for bad nonce")
	}

	time.Sleep(140 * time.Millisecond)
	if srv.Active() {
		t.Fatal("expected authweb server to shut down after timeout")
	}
}
