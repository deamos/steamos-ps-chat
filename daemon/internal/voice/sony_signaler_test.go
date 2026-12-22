package voice_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
)

func TestSonyRTCSignalerOfferAnswerAndLeaveFlow(t *testing.T) {
	var submittedAnswer string
	var deletedPeer bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessionManager/v2/partySessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"v2PartySessions": []map[string]any{
					{
						"sessionId": "p-123",
						"bridges": []map[string]any{
							{"bridgeId": "br-99", "bridgeToken": "tok-abc"},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rtcBridge/v1/bridges/br-99/peers":
			if r.Header.Get("X-PSN-BRIDGE-TOKEN") != "tok-abc" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer": map[string]any{
					"peerId": "peer-42",
					"offer":  map[string]any{"sdp": "v=0\r\no=- 1 2 IN IP4 127.0.0.1\r\n"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rtcBridge/v1/bridges/br-99/peers/peer-42/answer":
			var body struct {
				Answer struct {
					SDP string `json:"sdp"`
				} `json:"answer"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			submittedAnswer = body.Answer.SDP
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/rtcBridge/v1/bridges/br-99/peers/peer-42":
			deletedPeer = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	_ = v.Save(vault.Credentials{
		AccessToken:  "valid-tok",
		RefreshToken: "valid-ref",
		ExpiresAt:    time.Now().Add(time.Hour),
	})
	am := psn.NewAuthManager(v, psn.NewHTTPClient(srv.Client()), srv.URL)
	sig := voice.NewSonyRTCSignaler(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	offerSDP, err := sig.FetchOffer(context.Background(), "p-123")
	if err != nil {
		t.Fatalf("FetchOffer: %v", err)
	}
	if offerSDP == "" {
		t.Fatal("expected non-empty offer SDP")
	}
	if err := sig.SubmitAnswer(context.Background(), "p-123", "v=0\r\nanswer\r\n"); err != nil {
		t.Fatalf("SubmitAnswer: %v", err)
	}
	if submittedAnswer != "v=0\r\nanswer\r\n" {
		t.Fatalf("submittedAnswer = %q", submittedAnswer)
	}
	if err := sig.LeaveSession(context.Background(), "p-123"); err != nil {
		t.Fatalf("LeaveSession: %v", err)
	}
	if !deletedPeer {
		t.Fatal("expected DELETE peer on LeaveSession")
	}
}
