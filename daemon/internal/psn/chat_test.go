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
		case r.Method == http.MethodPost && r.URL.Path == "/api/gamingLoungeGroups/v1/groups/grp-1/threads/grp-1/messages":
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

func TestGetMessagesUsesPreviousCursorAndReachedEndOfPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("before") == "1#old-100" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages":         []map[string]any{{"messageUid": "1#old-50", "senderOnlineId": "Alex_PS5", "messageType": 1, "body": "Earlier"}},
				"previous":         "1#old-50",
				"next":             "1#old-50",
				"reachedEndOfPage": true,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messages":         []map[string]any{{"messageUid": "1#new-200", "senderOnlineId": "Alex_PS5", "messageType": 1, "body": "Latest"}},
			"previous":         "1#old-100",
			"next":             "1#new-200",
			"reachedEndOfPage": false,
		})
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	cc := psn.NewChatClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	p1, err := cc.GetMessages(context.Background(), "grp-1", "", 30)
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if p1.NextCursor != "1#old-100" {
		t.Fatalf("page1.NextCursor = %q, want 1#old-100", p1.NextCursor)
	}

	p2, err := cc.GetMessages(context.Background(), "grp-1", p1.NextCursor, 30)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if p2.NextCursor != "" {
		t.Fatalf("expected empty NextCursor when reachedEndOfPage=true, got %q", p2.NextCursor)
	}
}

func TestCreateDMGroup(t *testing.T) {
	var invited string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/gamingLoungeGroups/v1/groups" {
			var body struct {
				Invitees []struct {
					AccountID string `json:"accountId"`
				} `json:"invitees"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Invitees) == 1 {
				invited = body.Invitees[0].AccountID
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"groupId": "dm-grp-42"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	cc := psn.NewChatClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	gid, err := cc.CreateDMGroup(context.Background(), "999888777")
	if err != nil {
		t.Fatalf("CreateDMGroup: %v", err)
	}
	if gid != "dm-grp-42" || invited != "999888777" {
		t.Fatalf("got gid=%q invited=%q", gid, invited)
	}
}

func TestListThreadsExtractsMemberAccountIDsAndPartySessionID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"groups": []map[string]any{
				{
					"groupId": "grp-dm-1",
					"members": []map[string]any{
						{"accountId": "111", "onlineId": "MeUser"},
						{"accountId": "222", "onlineId": "FriendUser"},
					},
					"partySessions": []map[string]any{
						{"partySessionId": "ps-existing-99"},
					},
				},
			},
		})
	}))
	defer srv.Close()

	am := seedAuthManager(t, srv)
	cc := psn.NewChatClient(am, psn.NewHTTPClient(srv.Client()), srv.URL)

	threads, err := cc.ListThreads(context.Background())
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(threads) != 1 {
		t.Fatalf("len(threads) = %d, want 1", len(threads))
	}
	th := threads[0]
	if th.PartySessionID != "ps-existing-99" || !th.HasVoice {
		t.Fatalf("PartySessionID=%q HasVoice=%v", th.PartySessionID, th.HasVoice)
	}
	if len(th.MemberAccountIDs) != 2 || th.MemberAccountIDs[0] != "111" || th.MemberAccountIDs[1] != "222" {
		t.Fatalf("MemberAccountIDs = %+v", th.MemberAccountIDs)
	}
}
