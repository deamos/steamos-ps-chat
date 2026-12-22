package psn_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
)

func TestGetMessagesMapsMediaToPlaceholders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messages": []map[string]any{
				{"messageUid": "m1", "senderOnlineId": "Alex_PS5", "messageType": 1, "body": "Ready in 2 mins", "createdTimestamp": "1700000001000"},
				{"messageUid": "m2", "senderOnlineId": "Sam_99", "messageType": 3, "body": "", "createdTimestamp": "1700000002000"},
				{"messageUid": "m3", "senderOnlineId": "Alex_PS5", "messageType": 1013, "body": "", "createdTimestamp": "1700000003000"},
				{"messageUid": "m4", "senderOnlineId": "Sam_99", "messageType": 1011, "body": "", "createdTimestamp": "1700000004000"},
			},
			"next": "cursor-2",
		})
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	cc := psn.NewChatClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	page, err := cc.GetMessages(context.Background(), "grp-1", "", 20)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(page.Messages) != 4 || page.NextCursor != "cursor-2" {
		t.Fatalf("page = %+v", page)
	}
	wantBodies := []string{"Ready in 2 mins", "[Image]", "[Sticker]", "[Voice message]"}
	for i, want := range wantBodies {
		if page.Messages[i].Body != want {
			t.Fatalf("msg[%d].Body = %q, want %q", i, page.Messages[i].Body, want)
		}
	}
}

func TestSendMessageAndStartGroupVoice(t *testing.T) {
	var sentBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/gamingLoungeGroups/v1/members/me/groups/grp-1/threads/grp-1/messages":
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			sentBody, _ = payload["body"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"messageUid": "m-new"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/gamingLoungeGroups/v1/members/me/groups/grp-1/partySessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"partySessionId": "p-grp-1",
				"partyName":      "Squad Group",
				"joinable":       false,
				"maxMembers":     16,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	cc := psn.NewChatClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	if err := cc.SendMessage(context.Background(), "grp-1", "Joining from Steam Deck"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if sentBody != "Joining from Steam Deck" {
		t.Fatalf("sentBody = %q", sentBody)
	}

	party, err := cc.StartGroupVoice(context.Background(), "grp-1")
	if err != nil {
		t.Fatalf("StartGroupVoice: %v", err)
	}
	if party.ID != "p-grp-1" || party.Name != "Squad Group" {
		t.Fatalf("party = %+v", party)
	}
}
