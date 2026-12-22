package psn_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
)

func TestExchangeNPSSOAndSaveToVault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/authz/v3/oauth/authorize":
			if got := r.Header.Get("Cookie"); got != "npsso=test-npsso-64" {
				t.Errorf("Cookie = %q, want npsso=test-npsso-64", got)
			}
			w.Header().Set("Location", "com.scee.psxandroid.scecompcall://redirect/?code=v3.authcode123")
			w.WriteHeader(http.StatusFound)
		case "/api/authz/v3/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "acc-1",
				"refresh_token": "ref-1",
				"expires_in":    3600,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	am := psn.NewAuthManager(v, psn.NewHTTPClient(srv.Client()), srv.URL)
	creds, err := am.ExchangeNPSSO(context.Background(), "test-npsso-64")
	if err != nil {
		t.Fatalf("ExchangeNPSSO: %v", err)
	}
	if creds.AccessToken != "acc-1" || creds.RefreshToken != "ref-1" {
		t.Fatalf("creds = %+v", creds)
	}

	loaded, err := v.Load()
	if err != nil {
		t.Fatalf("vault.Load: %v", err)
	}
	if loaded.AccessToken != "acc-1" || loaded.RefreshToken != "ref-1" {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestConcurrentAccessTokenSingleRefresh(t *testing.T) {
	var refreshCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/authz/v3/oauth/token" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		refreshCalls.Add(1)
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "fresh-access-token",
			"refresh_token": "fresh-refresh-token",
			"expires_in":    3600,
		})
	}))
	defer srv.Close()

	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	if err := v.Save(vault.Credentials{
		AccessToken:  "expired-access",
		RefreshToken: "valid-refresh",
		ExpiresAt:    time.Now().Add(-1 * time.Minute),
	}); err != nil {
		t.Fatalf("vault.Save: %v", err)
	}

	am := psn.NewAuthManager(v, psn.NewHTTPClient(srv.Client()), srv.URL)

	var wg sync.WaitGroup
	tokens := make([]string, 10)
	errs := make([]error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = am.AccessToken(context.Background())
		}(i)
	}
	wg.Wait()

	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("refreshCalls = %d, want exactly 1", got)
	}
	for i := 0; i < 10; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d err: %v", i, errs[i])
		}
		if tokens[i] != "fresh-access-token" {
			t.Fatalf("goroutine %d token = %q, want fresh-access-token", i, tokens[i])
		}
	}
}
