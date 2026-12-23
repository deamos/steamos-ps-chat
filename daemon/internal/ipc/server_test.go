package ipc_test

import (
	"encoding/json"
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

func TestIPCStartGroupVoiceCreatesPartyAndInvitesOtherMember(t *testing.T) {
	var invitedIDs []string
	var createdName string
	psnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/gamingLoungeGroups/v1/members/me/groups"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"groups": []map[string]any{
					{
						"groupId": "grp-dm-7",
						"members": []map[string]any{
							{"accountId": "1001", "onlineId": "MyAccount"},
							{"accountId": "2002", "onlineId": "BuddyPS5"},
						},
					},
				},
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/users/me/profiles"):
			_ = json.NewEncoder(w).Encode(map[string]any{"accountId": "1001", "onlineId": "MyAccount"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/sessionManager/v2/partySessions":
			var body struct {
				V2PartySessions []struct {
					SessionName string `json:"sessionName"`
				} `json:"v2PartySessions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.V2PartySessions) > 0 {
				createdName = body.V2PartySessions[0].SessionName
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"v2PartySessions": []map[string]any{{"sessionId": "party-from-chat-7", "sessionName": createdName}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/sessionManager/v2/partySessions/party-from-chat-7/invitations":
			var body struct {
				Invitations []struct {
					To struct {
						AccountID string `json:"accountId"`
					} `json:"to"`
				} `json:"invitations"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, inv := range body.Invitations {
				invitedIDs = append(invitedIDs, inv.To.AccountID)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer psnSrv.Close()

	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	_ = v.Save(vault.Credentials{
		AccessToken: "tok",
		ExpiresAt:   time.Now().Add(time.Hour),
	})
	hc := psn.NewHTTPClient(psnSrv.Client())
	am := psn.NewAuthManager(v, hc, psnSrv.URL)
	sc := psn.NewSocialClient(am, hc, psnSrv.URL)
	cc := psn.NewChatClient(am, hc, psnSrv.URL)
	pw := audio.NewPipeWireBridge(nil)
	ve := voice.NewEngine(voice.EngineConfig{AudioBridge: pw, Signaler: voice.NewStubSignaler()})
	t.Cleanup(func() { _ = ve.Close() })

	secret := "ipc-secret"
	srv := ipc.NewServer(ipc.Deps{Secret: secret, Auth: am, Social: sc, Chat: cc, Voice: ve, Audio: pw})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/chats/grp-dm-7/voice", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /chats/grp-dm-7/voice: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, body = %s", resp.StatusCode, string(body))
	}
	var party psn.PartySummary
	if err := json.NewDecoder(resp.Body).Decode(&party); err != nil {
		t.Fatalf("decode party: %v", err)
	}
	if party.ID != "party-from-chat-7" || createdName != "BuddyPS5" {
		t.Fatalf("party=%+v createdName=%q", party, createdName)
	}
	if len(invitedIDs) != 1 || invitedIDs[0] != "2002" {
		t.Fatalf("invitedIDs = %+v, want [2002]", invitedIDs)
	}
	if got := ve.State().PartyID; got != "party-from-chat-7" {
		t.Fatalf("voice PartyID = %q, want party-from-chat-7", got)
	}
}

func TestIPCPersistsDisconnectedAndSignedOutStateAcrossRestart(t *testing.T) {
	settingsDir := t.TempDir()
	if err := psn.WriteSettingsTemplate(settingsDir, "old-npsso-value"); err != nil {
		t.Fatalf("WriteSettingsTemplate: %v", err)
	}

	makeServer := func() (*httptest.Server, *ipc.Server, *psn.AuthManager) {
		v, err := vault.New(settingsDir)
		if err != nil {
			t.Fatalf("vault.New: %v", err)
		}
		am := psn.NewAuthManager(v, psn.NewHTTPClient(nil), "http://127.0.0.1:1")
		pw := audio.NewPipeWireBridge(nil)
		ve := voice.NewEngine(voice.EngineConfig{AudioBridge: pw, Signaler: voice.NewStubSignaler()})
		t.Cleanup(func() { _ = ve.Close() })
		srv := ipc.NewServer(ipc.Deps{
			Secret:      "sec",
			SettingsDir: settingsDir,
			Auth:        am,
			Voice:       ve,
			Audio:       pw,
		})
		ts := httptest.NewServer(srv.Handler())
		t.Cleanup(ts.Close)
		return ts, srv, am
	}

	// Seed an authenticated vault.
	v, _ := vault.New(settingsDir)
	_ = v.Save(vault.Credentials{AccessToken: "tok", RefreshToken: "ref", ExpiresAt: time.Now().Add(time.Hour)})

	ts1, _, _ := makeServer()
	req, _ := http.NewRequest(http.MethodPost, ts1.URL+"/connection/disconnect", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer sec")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("disconnect: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// Simulate reboot: a brand-new server reading the same settingsDir must stay disconnected.
	ts2, srv2, _ := makeServer()
	if !srv2.IsDisconnected() {
		t.Fatalf("expected restarted server to remain disconnected")
	}

	// Reconnect persists disconnected=false.
	req, _ = http.NewRequest(http.MethodPost, ts2.URL+"/connection/connect", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer sec")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("connect: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	_, srv3, _ := makeServer()
	if srv3.IsDisconnected() {
		t.Fatalf("expected restarted server after connect to be connected")
	}

	// Sign out clears npsso in settings.json and sets loggedOut=true so reboot stays signed out.
	req, _ = http.NewRequest(http.MethodPost, ts2.URL+"/auth/signout", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer sec")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("signout: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	cfg, err := psn.ReadSettingsFile(settingsDir)
	if err != nil {
		t.Fatalf("ReadSettingsFile: %v", err)
	}
	if !cfg.LoggedOut || cfg.NPSSO != "" {
		t.Fatalf("expected LoggedOut=true and empty NPSSO after signout, got %+v", cfg)
	}
	_, _, am4 := makeServer()
	if am4.IsAuthenticated() {
		t.Fatalf("expected restarted server after signout to stay logged out")
	}
}

func TestIPCInviteToParty(t *testing.T) {
	var invited []string
	var invitePath string
	psnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		invitePath = r.URL.Path
		var body struct {
			Invitations []struct {
				To struct {
					AccountID string `json:"accountId"`
				} `json:"to"`
			} `json:"invitations"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, inv := range body.Invitations {
			invited = append(invited, inv.To.AccountID)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer psnSrv.Close()

	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	_ = v.Save(vault.Credentials{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)})
	hc := psn.NewHTTPClient(psnSrv.Client())
	am := psn.NewAuthManager(v, hc, psnSrv.URL)
	sc := psn.NewSocialClient(am, hc, psnSrv.URL)
	pw := audio.NewPipeWireBridge(nil)
	ve := voice.NewEngine(voice.EngineConfig{AudioBridge: pw, Signaler: voice.NewStubSignaler()})
	t.Cleanup(func() { _ = ve.Close() })

	srv := ipc.NewServer(ipc.Deps{Secret: "sec", Auth: am, Social: sc, Voice: ve, Audio: pw})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/parties/party-abc/invite", strings.NewReader(`{"accountIds":["333","444"]}`))
	req.Header.Set("Authorization", "Bearer sec")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /parties/party-abc/invite: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, body = %s", resp.StatusCode, string(body))
	}
	if invitePath != "/api/sessionManager/v2/partySessions/party-abc/invitations" {
		t.Fatalf("invitePath = %q", invitePath)
	}
	if len(invited) != 2 || invited[0] != "333" || invited[1] != "444" {
		t.Fatalf("invited = %+v, want [333 444]", invited)
	}
}

func TestIPCPartySoundsSettingDefaultsTrueAndPersists(t *testing.T) {
	settingsDir := t.TempDir()
	v, err := vault.New(settingsDir)
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	am := psn.NewAuthManager(v, psn.NewHTTPClient(nil), "http://127.0.0.1:1")
	pw := audio.NewPipeWireBridge(nil)
	ve := voice.NewEngine(voice.EngineConfig{AudioBridge: pw, Signaler: voice.NewStubSignaler()})
	t.Cleanup(func() { _ = ve.Close() })

	srv1 := ipc.NewServer(ipc.Deps{Secret: "sec", SettingsDir: settingsDir, Auth: am, Voice: ve, Audio: pw})
	ts1 := httptest.NewServer(srv1.Handler())
	defer ts1.Close()

	// Default should be true.
	req, _ := http.NewRequest(http.MethodGet, ts1.URL+"/state", nil)
	req.Header.Set("Authorization", "Bearer sec")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /state: %v", err)
	}
	var st1 ipc.AppState
	_ = json.NewDecoder(resp.Body).Decode(&st1)
	resp.Body.Close()
	if !st1.PartySoundsEnabled {
		t.Fatalf("expected PartySoundsEnabled default true")
	}

	// Toggle off via POST /audio/devices and verify persistence on a restarted server.
	req, _ = http.NewRequest(http.MethodPost, ts1.URL+"/audio/devices", strings.NewReader(`{"partySoundsEnabled":false}`))
	req.Header.Set("Authorization", "Bearer sec")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /audio/devices: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	srv2 := ipc.NewServer(ipc.Deps{Secret: "sec", SettingsDir: settingsDir, Auth: am, Voice: ve, Audio: pw})
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()

	req, _ = http.NewRequest(http.MethodGet, ts2.URL+"/state", nil)
	req.Header.Set("Authorization", "Bearer sec")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /state 2: %v", err)
	}
	var st2 ipc.AppState
	_ = json.NewDecoder(resp.Body).Decode(&st2)
	resp.Body.Close()
	if st2.PartySoundsEnabled {
		t.Fatalf("expected PartySoundsEnabled=false to persist across restart")
	}
}
