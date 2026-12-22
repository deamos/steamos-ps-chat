package psn_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
)

func seedAuthManager(t *testing.T, srv *httptest.Server) *psn.AuthManager {
	t.Helper()
	v, err := vault.New(t.TempDir())
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	if err := v.Save(vault.Credentials{
		AccessToken:  "valid-access-token",
		RefreshToken: "valid-refresh-token",
		ExpiresAt:    time.Now().Add(1 * time.Hour),
	}); err != nil {
		t.Fatalf("vault.Save: %v", err)
	}
	return psn.NewAuthManager(v, psn.NewHTTPClient(srv.Client()), srv.URL)
}

func TestListOnlineFriendsAndOpenParties(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer valid-access-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/userProfile/v1/internal/users/me/friends":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"friends": []string{"1", "2", "4"},
			})
		case "/api/userProfile/v1/internal/users/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profiles": []map[string]any{
					{"onlineId": "Idle_User"},
					{"onlineId": "Gamer_PS5"},
					{"onlineId": "Offline_Guy"},
				},
			})
		case "/api/userProfile/v1/internal/users/basicPresences":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"basicPresences": []map[string]any{
					{"accountId": "1", "availability": "availableToPlay", "primaryPlatformInfo": map[string]any{"onlineStatus": "online"}},
					{"accountId": "2", "availability": "availableToPlay", "primaryPlatformInfo": map[string]any{"onlineStatus": "online"}, "gameTitleInfoList": []map[string]any{{"titleName": "Helldivers 2"}}},
					{"accountId": "4", "availability": "unavailable", "primaryPlatformInfo": map[string]any{"onlineStatus": "offline"}},
				},
			})
		case "/api/sessionManager/v2/friends/partySessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"v2PartySessions": []map[string]any{
					{
						"partySessionId": "p-open-1",
						"partyName":      "Friday Night Co-op",
						"joinable":       true,
						"maxMembers":     8,
						"members": []map[string]any{
							{"accountId": "3", "onlineId": "Party_Host", "isHost": true},
						},
					},
				},
			})
		case "/api/sessionManager/v2/users/me/partySessionsInvitations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"invitations": []map[string]any{
					{
						"invitationId":   "inv-99",
						"partySessionId": "p-closed-9",
						"partyName":      "Squad Closed",
						"fromOnlineId":   "Gamer_PS5",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	sc := psn.NewSocialClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	friends, err := sc.ListOnlineFriends(context.Background())
	if err != nil {
		t.Fatalf("ListOnlineFriends: %v", err)
	}
	if len(friends) != 2 {
		t.Fatalf("len(friends) = %d, want 2 online friends", len(friends))
	}
	if friends[0].OnlineID != "Gamer_PS5" || friends[1].OnlineID != "Idle_User" {
		t.Fatalf("unexpected friend sort order: %+v", friends)
	}

	parties, err := sc.ListOpenParties(context.Background())
	if err != nil {
		t.Fatalf("ListOpenParties: %v", err)
	}
	if len(parties) != 1 || parties[0].ID != "p-open-1" || parties[0].Name != "Friday Night Co-op" {
		t.Fatalf("parties = %+v", parties)
	}

	invites, err := sc.ListPendingInvites(context.Background())
	if err != nil {
		t.Fatalf("ListPendingInvites: %v", err)
	}
	if len(invites) != 1 || invites[0].InviteID != "inv-99" || invites[0].PartyID != "p-closed-9" {
		t.Fatalf("invites = %+v", invites)
	}
}

func TestSetOnlineStatusDegradedMode(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		am := seedAuthManager(t, srv)
		sc := psn.NewSocialClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

		err := sc.SetOnlineStatus(context.Background(), psn.StatusBusy)
		srv.Close()
		if !errors.Is(err, psn.ErrPresenceWriteUnsupported) {
			t.Fatalf("status %d -> err = %v, want ErrPresenceWriteUnsupported", code, err)
		}
	}
}

func TestCreatePartyV2PayloadAndOptionalName(t *testing.T) {
	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/sessionManager/v2/partySessions" {
			_ = json.NewDecoder(r.Body).Decode(&gotPayload)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"v2PartySessions": []map[string]any{{"sessionId": "party-uuid-123"}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	sc := psn.NewSocialClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)
	party, err := sc.CreateParty(context.Background(), "", true, nil)
	if err != nil {
		t.Fatalf("CreateParty: %v", err)
	}
	if party.ID != "party-uuid-123" || party.Name != "PlayStation Party" {
		t.Fatalf("party = %+v", party)
	}
	sessions, ok := gotPayload["v2PartySessions"].([]any)
	if !ok || len(sessions) != 1 {
		t.Fatalf("expected v2PartySessions array, got %+v", gotPayload)
	}
}
