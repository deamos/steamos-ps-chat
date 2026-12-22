package psn_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
)

func TestHTTPClientRespectsRetryAfterAndBackoff(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	client := psn.NewHTTPClient(srv.Client())
	client.BaseBackoff = 5 * time.Millisecond

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(context.Background(), req)
	if err != nil {
		t.Fatalf("Do failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2", attempts.Load())
	}

	// Persistent 503 stops after max retries
	var failAttempts atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failAttempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()

	req2, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, failSrv.URL, nil)
	resp2, err := client.Do(context.Background(), req2)
	if err != nil {
		t.Fatalf("Do on 503 unexpected err: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp2.StatusCode)
	}
	if failAttempts.Load() != 4 {
		t.Fatalf("failAttempts = %d, want 4 (1 initial + 3 retries)", failAttempts.Load())
	}
}
