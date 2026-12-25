package psn

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Centralized PSN mobile endpoints so Phase 0 live-capture adjustments stay in one place.
const (
	epFriendsList         = "/api/userProfile/v1/internal/users/me/friends"
	epMyProfile           = "/api/userProfile/v1/internal/users/me/profiles"
	epMyPresence          = "/api/userProfile/v1/internal/users/me/basicPresences?type=primary"
	epProfilesBatch       = "/api/userProfile/v1/internal/users/profiles"
	epPresencesBatch      = "/api/userProfile/v1/internal/users/basicPresences"
	epPresenceWrite       = "/api/userProfile/v1/internal/users/me/availability"
	epPartySessions       = "/api/sessionManager/v2/partySessions"
	epMyPartySessions     = "/api/sessionManager/v2/users/me/partySessions"
	epFriendPartySessions = "/api/sessionManager/v2/friends/partySessions"
	epGroupOpenParties    = "/api/gamingLoungeGroups/v1/members/me/groups/openPartySessions"
	epPartyInvites        = "/api/sessionManager/v2/users/me/partySessionsInvitations"
)

func (s *SocialClient) GetMyProfile(ctx context.Context) (SelfProfile, error) {
	// While authenticated and connected through the plugin, default to Online
	// unless Sony explicitly reports Busy (console primary presence may report
	// "offline" when the PS5 itself is powered off).
	out := SelfProfile{OnlineStatus: StatusOnline}

	accountID, err := s.auth.AccountID(ctx)
	if err == nil && accountID != "" {
		out.AccountID = accountID
	}
	profilePath := epMyProfile
	if accountID != "" {
		profilePath = fmt.Sprintf("/api/userProfile/v1/internal/users/%s/profiles", url.PathEscape(accountID))
	}

	var profResp struct {
		AccountID      string `json:"accountId"`
		OnlineID       string `json:"onlineId"`
		PersonalDetail struct {
			FirstName       string `json:"firstName"`
			LastName        string `json:"lastName"`
			ProfilePictures []struct {
				Size string `json:"size"`
				URL  string `json:"url"`
			} `json:"profilePictures"`
		} `json:"personalDetail"`
		Avatars []struct {
			Size string `json:"size"`
			URL  string `json:"url"`
		} `json:"avatars"`
		Profile *struct {
			AccountID      string `json:"accountId"`
			OnlineID       string `json:"onlineId"`
			PersonalDetail struct {
				FirstName       string `json:"firstName"`
				LastName        string `json:"lastName"`
				ProfilePictures []struct {
					Size string `json:"size"`
					URL  string `json:"url"`
				} `json:"profilePictures"`
			} `json:"personalDetail"`
			Avatars []struct {
				Size string `json:"size"`
				URL  string `json:"url"`
			} `json:"avatars"`
		} `json:"profile"`
	}

	if _, err := s.authedJSON(ctx, http.MethodGet, profilePath, nil, &profResp); err == nil {
		out.AccountID = profResp.AccountID
		out.OnlineID = profResp.OnlineID
		fn, ln := profResp.PersonalDetail.FirstName, profResp.PersonalDetail.LastName
		pics := profResp.PersonalDetail.ProfilePictures
		avs := profResp.Avatars
		if profResp.Profile != nil {
			if out.AccountID == "" {
				out.AccountID = profResp.Profile.AccountID
			}
			if out.OnlineID == "" {
				out.OnlineID = profResp.Profile.OnlineID
			}
			if fn == "" && ln == "" {
				fn, ln = profResp.Profile.PersonalDetail.FirstName, profResp.Profile.PersonalDetail.LastName
			}
			if len(pics) == 0 {
				pics = profResp.Profile.PersonalDetail.ProfilePictures
			}
			if len(avs) == 0 {
				avs = profResp.Profile.Avatars
			}
		}
		out.DisplayName = strings.TrimSpace(fn + " " + ln)
		for _, p := range pics {
			if p.Size == "m" || out.AvatarURL == "" {
				out.AvatarURL = p.URL
			}
		}
		if out.AvatarURL == "" {
			for _, a := range avs {
				if a.Size == "m" || out.AvatarURL == "" {
					out.AvatarURL = a.URL
				}
			}
		}
	}

	var presResp struct {
		BasicPresence struct {
			Availability        string `json:"availability"`
			PrimaryPlatformInfo struct {
				OnlineStatus string `json:"onlineStatus"`
			} `json:"primaryPlatformInfo"`
		} `json:"basicPresence"`
	}
	if _, err := s.authedJSON(ctx, http.MethodGet, epMyPresence, nil, &presResp); err == nil {
		if presResp.BasicPresence.PrimaryPlatformInfo.OnlineStatus == "online" ||
			presResp.BasicPresence.Availability == "availableToPlay" {
			out.OnlineStatus = StatusOnline
		} else if presResp.BasicPresence.PrimaryPlatformInfo.OnlineStatus == "busy" {
			out.OnlineStatus = StatusBusy
		}
	}

	return out, nil
}

type SocialClient struct {
	auth    *AuthManager
	http    *HTTPClient
	baseURL string

	groupPartiesMu           sync.Mutex
	groupPartiesCache        []struct{ SessionID, Name string }
	groupPartiesCachedAt     time.Time
	groupPartiesBackoffUntil time.Time
}

func NewSocialClient(auth *AuthManager, httpClient *HTTPClient, baseURL string) *SocialClient {
	if baseURL == "" {
		baseURL = DefaultAPIBaseURL
	}
	if httpClient == nil {
		httpClient = NewHTTPClient(nil)
	}
	return &SocialClient{
		auth:    auth,
		http:    httpClient,
		baseURL: strings.TrimRight(baseURL, "/"),
	}
}

func (s *SocialClient) authedJSONWithHeaders(ctx context.Context, method, path string, extraHeaders map[string]string, body any, out any) (int, error) {
	tok, err := s.auth.AccessToken(ctx)
	if err != nil {
		return 0, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := s.http.Do(ctx, req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, fmt.Errorf("psn social %s %s: status %d", method, path, resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func (s *SocialClient) authedJSON(ctx context.Context, method, path string, body any, out any) (int, error) {
	return s.authedJSONWithHeaders(ctx, method, path, nil, body, out)
}

func (s *SocialClient) RawRequest(ctx context.Context, method, path, body string) (int, string, error) {
	tok, err := s.auth.AccessToken(ctx)
	if err != nil {
		return 0, "", err
	}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reader)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(ctx, req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	return resp.StatusCode, string(raw), nil
}

// GetAvatarsByAccountIDs batch-fetches avatar URLs for the given PSN account IDs
// in chunks of 50 via epProfilesBatch, returning lowercase onlineId -> avatarUrl.
func (s *SocialClient) GetAvatarsByAccountIDs(ctx context.Context, accountIDs []string) (map[string]string, error) {
	out := make(map[string]string)
	seen := make(map[string]struct{}, len(accountIDs))
	ids := make([]string, 0, len(accountIDs))
	for _, id := range accountIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return out, nil
	}

	for start := 0; start < len(ids); start += 50 {
		end := start + 50
		if end > len(ids) {
			end = len(ids)
		}
		joined := strings.Join(ids[start:end], ",")
		var profResp struct {
			Profiles []struct {
				OnlineID string `json:"onlineId"`
				Avatars  []struct {
					Size string `json:"size"`
					URL  string `json:"url"`
				} `json:"avatars"`
			} `json:"profiles"`
		}
		if _, err := s.authedJSON(ctx, http.MethodGet, epProfilesBatch+"?accountIds="+joined, nil, &profResp); err != nil {
			return out, err
		}
		for _, p := range profResp.Profiles {
			if p.OnlineID == "" {
				continue
			}
			avatarURL := ""
			for _, a := range p.Avatars {
				if a.URL == "" {
					continue
				}
				if a.Size == "m" || avatarURL == "" {
					avatarURL = a.URL
				}
			}
			if avatarURL != "" {
				out[strings.ToLower(p.OnlineID)] = avatarURL
			}
		}
	}
	return out, nil
}

func (s *SocialClient) ListOnlineFriends(ctx context.Context) ([]Friend, error) {
	var idResp struct {
		Friends []string `json:"friends"`
	}
	if _, err := s.authedJSON(ctx, http.MethodGet, epFriendsList+"?limit=100", nil, &idResp); err != nil {
		return nil, err
	}
	if len(idResp.Friends) == 0 {
		return []Friend{}, nil
	}

	// Batch-fetch profiles and presences in chunks of 50 (Sony's live schema).
	online := make([]Friend, 0)
	for start := 0; start < len(idResp.Friends); start += 50 {
		end := start + 50
		if end > len(idResp.Friends) {
			end = len(idResp.Friends)
		}
		chunk := idResp.Friends[start:end]
		joined := strings.Join(chunk, ",")

		var profResp struct {
			Profiles []struct {
				OnlineID string `json:"onlineId"`
				Avatars  []struct {
					Size string `json:"size"`
					URL  string `json:"url"`
				} `json:"avatars"`
			} `json:"profiles"`
		}
		if _, err := s.authedJSON(ctx, http.MethodGet, epProfilesBatch+"?accountIds="+joined, nil, &profResp); err != nil {
			return nil, err
		}

		var presResp struct {
			BasicPresences []struct {
				AccountID           string `json:"accountId"`
				Availability        string `json:"availability"`
				PrimaryPlatformInfo struct {
					OnlineStatus string `json:"onlineStatus"`
					Platform     string `json:"platform"`
				} `json:"primaryPlatformInfo"`
				GameTitleInfoList []struct {
					TitleName string `json:"titleName"`
				} `json:"gameTitleInfoList"`
			} `json:"basicPresences"`
		}
		if _, err := s.authedJSON(ctx, http.MethodGet, epPresencesBatch+"?accountIds="+joined+"&type=primary", nil, &presResp); err != nil {
			return nil, err
		}

		presByID := make(map[string]struct {
			status OnlineStatus
			game   string
		}, len(presResp.BasicPresences))
		for _, p := range presResp.BasicPresences {
			st := StatusOffline
			if p.PrimaryPlatformInfo.OnlineStatus == "online" || p.Availability == "availableToPlay" {
				st = StatusOnline
			} else if p.PrimaryPlatformInfo.OnlineStatus == "busy" {
				st = StatusBusy
			}
			game := ""
			if len(p.GameTitleInfoList) > 0 {
				game = p.GameTitleInfoList[0].TitleName
			}
			presByID[p.AccountID] = struct {
				status OnlineStatus
				game   string
			}{status: st, game: game}
		}

		for i, accID := range chunk {
			pres, ok := presByID[accID]
			if !ok || (pres.status != StatusOnline && pres.status != StatusBusy) {
				continue
			}
			onlineID := accID
			avatar := ""
			if i < len(profResp.Profiles) {
				if profResp.Profiles[i].OnlineID != "" {
					onlineID = profResp.Profiles[i].OnlineID
				}
				for _, av := range profResp.Profiles[i].Avatars {
					if av.Size == "m" || avatar == "" {
						avatar = av.URL
					}
				}
			}
			online = append(online, Friend{
				AccountID:    accID,
				OnlineID:     onlineID,
				AvatarURL:    avatar,
				OnlineStatus: pres.status,
				GameTitle:    pres.game,
			})
		}
	}

	sort.SliceStable(online, func(i, j int) bool {
		return friendRank(online[i]) < friendRank(online[j])
	})
	return online, nil
}

func friendRank(f Friend) int {
	switch {
	case f.InParty:
		return 0
	case f.GameTitle != "":
		return 1
	default:
		return 2
	}
}

func (s *SocialClient) ListOpenParties(ctx context.Context) ([]PartySummary, error) {
	seen := make(map[string]struct{})
	open := make([]PartySummary, 0)

	addRaw := func(raw []PartySummary) {
		for _, p := range raw {
			id := p.ID
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			if p.Name == "" {
				p.Name = "PlayStation Party"
			}
			if p.MaxMembers == 0 {
				p.MaxMembers = 16
			}
			if p.Members == nil {
				p.Members = []PartyMember{}
			}
			p.Joinable = true
			open = append(open, p)
		}
	}

	var myResp struct {
		V2UserPartySessions []struct {
			SessionID   string `json:"sessionId"`
			SessionName string `json:"sessionName"`
		} `json:"v2UserPartySessions"`
	}
	if _, err := s.authedJSON(ctx, http.MethodGet, epMyPartySessions, nil, &myResp); err == nil {
		for _, m := range myResp.V2UserPartySessions {
			hydrated := s.fetchPartyDetail(ctx, m.SessionID, m.SessionName)
			addRaw([]PartySummary{hydrated})
		}
	}

	var friendResp struct {
		V2PartySessions        []PartySummary `json:"v2PartySessions"`
		V2FriendsPartySessions []PartySummary `json:"v2FriendsPartySessions"`
		PartySessions          []PartySummary `json:"partySessions"`
	}
	if _, err := s.authedJSON(ctx, http.MethodGet, epFriendPartySessions, nil, &friendResp); err == nil {
		addRaw(friendResp.V2PartySessions)
		addRaw(friendResp.V2FriendsPartySessions)
		addRaw(friendResp.PartySessions)
	}

	// epGroupOpenParties shares Sony's gamingLoungeGroups/v1 15-minute quota bucket
	// with ListThreads, so cache it for 5m and back off on 429s.
	groupSessions := s.getCachedGroupOpenParties(ctx)
	for _, g := range groupSessions {
		hydrated := s.fetchPartyDetail(ctx, g.SessionID, g.Name)
		addRaw([]PartySummary{hydrated})
	}

	return open, nil
}

func (s *SocialClient) getCachedGroupOpenParties(ctx context.Context) []struct{ SessionID, Name string } {
	const groupPartiesCacheTTL = 5 * time.Minute
	now := time.Now()

	s.groupPartiesMu.Lock()
	if now.Before(s.groupPartiesBackoffUntil) || (!s.groupPartiesCachedAt.IsZero() && now.Sub(s.groupPartiesCachedAt) < groupPartiesCacheTTL) {
		cached := append([]struct{ SessionID, Name string }(nil), s.groupPartiesCache...)
		s.groupPartiesMu.Unlock()
		return cached
	}
	s.groupPartiesMu.Unlock()

	var groupResp struct {
		OpenPartySessions []struct {
			SessionID string `json:"sessionId"`
			Name      string `json:"sessionName"`
		} `json:"openPartySessions"`
	}
	status, err := s.authedJSON(ctx, http.MethodGet, epGroupOpenParties, nil, &groupResp)
	if err != nil {
		s.groupPartiesMu.Lock()
		if status == http.StatusTooManyRequests || strings.Contains(err.Error(), "429") {
			s.groupPartiesBackoffUntil = time.Now().Add(5 * time.Minute)
			log.Printf("[psn-social] epGroupOpenParties hit 429; backing off for 5m: %v", err)
		}
		cached := append([]struct{ SessionID, Name string }(nil), s.groupPartiesCache...)
		s.groupPartiesMu.Unlock()
		return cached
	}

	fresh := make([]struct{ SessionID, Name string }, 0, len(groupResp.OpenPartySessions))
	for _, g := range groupResp.OpenPartySessions {
		fresh = append(fresh, struct{ SessionID, Name string }{SessionID: g.SessionID, Name: g.Name})
	}
	s.groupPartiesMu.Lock()
	s.groupPartiesCache = fresh
	s.groupPartiesCachedAt = time.Now()
	s.groupPartiesBackoffUntil = time.Time{}
	s.groupPartiesMu.Unlock()
	return fresh
}

func (s *SocialClient) fetchPartyDetail(ctx context.Context, sessionID, fallbackName string) PartySummary {
	out := PartySummary{
		ID:         sessionID,
		Name:       fallbackName,
		Joinable:   true,
		MaxMembers: 16,
		Members:    []PartyMember{},
	}
	if sessionID == "" {
		return out
	}
	var detail struct {
		V2PartySessions []struct {
			SessionID   string `json:"sessionId"`
			SessionName string `json:"sessionName"`
			MaxMembers  int    `json:"maxMembers"`
			Members     []struct {
				AccountID string `json:"accountId"`
				OnlineID  string `json:"onlineId"`
			} `json:"members"`
		} `json:"v2PartySessions"`
	}
	headers := map[string]string{"X-PSN-SESSION-MANAGER-SESSION-IDS": sessionID}
	if _, err := s.authedJSONWithHeaders(ctx, http.MethodGet, epPartySessions+"?view=v3", headers, nil, &detail); err == nil {
		for _, p := range detail.V2PartySessions {
			if p.SessionID != "" && p.SessionID != sessionID {
				continue
			}
			if p.SessionName != "" {
				out.Name = p.SessionName
			}
			if p.MaxMembers > 0 {
				out.MaxMembers = p.MaxMembers
			}
			for _, m := range p.Members {
				out.Members = append(out.Members, PartyMember{
					AccountID: m.AccountID,
					OnlineID:  m.OnlineID,
				})
			}
			break
		}
	}
	return out
}

func (s *SocialClient) ListPendingInvites(ctx context.Context) ([]PartyInvite, error) {
	type rawInvite struct {
		InvitationID   string `json:"invitationId"`
		PartySessionID string `json:"partySessionId"`
		PartyName      string `json:"partyName"`
		FromOnlineID   string `json:"fromOnlineId"`
		From           struct {
			OnlineID string `json:"onlineId"`
		} `json:"from"`
		PartySession struct {
			PartySessionID string `json:"partySessionId"`
			SessionID      string `json:"sessionId"`
			Name           string `json:"name"`
		} `json:"partySession"`
	}
	var resp struct {
		PartySessionsInvitations []rawInvite `json:"partySessionsInvitations"`
		Invitations              []rawInvite `json:"invitations"`
	}
	if _, err := s.authedJSON(ctx, http.MethodGet, epPartyInvites, nil, &resp); err != nil {
		return nil, err
	}
	raw := resp.PartySessionsInvitations
	if len(raw) == 0 {
		raw = resp.Invitations
	}
	out := make([]PartyInvite, 0, len(raw))
	for _, r := range raw {
		partyID := r.PartySessionID
		if partyID == "" {
			partyID = r.PartySession.PartySessionID
		}
		if partyID == "" {
			partyID = r.PartySession.SessionID
		}
		partyName := r.PartyName
		if partyName == "" {
			partyName = r.PartySession.Name
		}
		from := strings.TrimSpace(r.FromOnlineID)
		if from == "" {
			from = strings.TrimSpace(r.From.OnlineID)
		}
		out = append(out, PartyInvite{
			InviteID:     r.InvitationID,
			PartyID:      partyID,
			PartyName:    partyName,
			FromOnlineID: from,
		})
	}
	return out, nil
}

func defaultMemberCustomData4() string {
	slots := []string{"", "", "1", "0", "6.2.0", "0", "0", "0", "", ""}
	raw, _ := json.Marshal(slots)
	return base64.StdEncoding.EncodeToString(raw)
}

func (s *SocialClient) CreateParty(ctx context.Context, name string, open bool, inviteAccountIDs []string) (PartySummary, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "PlayStation Party"
	}
	if len(name) > 32 {
		name = name[:32]
	}

	joinableUserType := "INVITE_ONLY"
	visibilityType := "INVITE_ONLY"
	if open {
		joinableUserType = "FRIENDS"
		visibilityType = "FRIENDS_ONLY"
	}

	payload := map[string]any{
		"v2PartySessions": []map[string]any{
			{
				"sessionType":      "ROOM",
				"sessionName":      name,
				"maxMembers":       16,
				"joinableUserType": joinableUserType,
				"visibilityType":   visibilityType,
				"members": []map[string]any{
					{
						"accountId":          "me",
						"platform":           "me",
						"voiceChatActivated": true,
						"customData4":        defaultMemberCustomData4(),
						"pushContexts":       []map[string]string{{"contextId": uuid.NewString()}},
					},
				},
			},
		},
	}

	var resp struct {
		V2PartySessions []struct {
			SessionID   string `json:"sessionId"`
			SessionName string `json:"sessionName"`
		} `json:"v2PartySessions"`
		PartySessionID string `json:"partySessionId"`
		SessionID      string `json:"sessionId"`
	}
	if _, err := s.authedJSON(ctx, http.MethodPost, epPartySessions, payload, &resp); err != nil {
		return PartySummary{}, err
	}

	sessionID := resp.PartySessionID
	if sessionID == "" {
		sessionID = resp.SessionID
	}
	if sessionID == "" && len(resp.V2PartySessions) > 0 {
		sessionID = resp.V2PartySessions[0].SessionID
	}
	if sessionID == "" {
		return PartySummary{}, fmt.Errorf("psn: Sony did not return a party session ID")
	}

	if len(inviteAccountIDs) > 0 {
		_ = s.InviteToParty(ctx, sessionID, inviteAccountIDs)
	}

	return PartySummary{
		ID:         sessionID,
		Name:       name,
		Joinable:   open,
		MaxMembers: 16,
		Members:    []PartyMember{},
	}, nil
}

func (s *SocialClient) InviteToParty(ctx context.Context, partyID string, accountIDs []string) error {
	partyID = strings.TrimSpace(partyID)
	if partyID == "" {
		return fmt.Errorf("psn: missing partySessionId")
	}
	invList := make([]map[string]any, 0, len(accountIDs))
	for _, id := range accountIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			invList = append(invList, map[string]any{"to": map[string]string{"accountId": id}})
		}
	}
	if len(invList) == 0 {
		return fmt.Errorf("psn: no accountIds to invite")
	}
	invPath := fmt.Sprintf("%s/%s/invitations", epPartySessions, url.PathEscape(partyID))
	_, err := s.authedJSON(ctx, http.MethodPost, invPath, map[string]any{
		"invitations":    invList,
		"invitationType": "NORMAL",
	}, nil)
	return err
}

func (s *SocialClient) JoinParty(ctx context.Context, partyID string) (PartySummary, error) {
	path := fmt.Sprintf("%s/%s/members", epPartySessions, url.PathEscape(partyID))
	joinBody := map[string]any{
		"members": []map[string]any{
			{
				"accountId":          "me",
				"platform":           "me",
				"voiceChatActivated": false,
				"customData4":        defaultMemberCustomData4(),
				"pushContexts":       []map[string]string{{"contextId": uuid.NewString()}},
			},
		},
	}
	code, err := s.authedJSON(ctx, http.MethodPost, path, joinBody, nil)
	if err != nil {
		// If already a member (e.g. creator), return hydrated party detail cleanly.
		if code == http.StatusConflict || code == http.StatusBadRequest || code == http.StatusForbidden {
			return s.fetchPartyDetail(ctx, partyID, ""), nil
		}
		return PartySummary{}, err
	}
	return s.fetchPartyDetail(ctx, partyID, ""), nil
}

func (s *SocialClient) LeaveParty(ctx context.Context, partyID string) error {
	path := fmt.Sprintf("%s/%s/members/me", epPartySessions, url.PathEscape(partyID))
	_, err := s.authedJSON(ctx, http.MethodDelete, path, nil, nil)
	return err
}

func (s *SocialClient) RespondInvite(ctx context.Context, inviteID string, accept bool) error {
	action := "decline"
	if accept {
		action = "accept"
	}
	path := fmt.Sprintf("%s/%s/%s", epPartyInvites, url.PathEscape(inviteID), action)
	_, err := s.authedJSON(ctx, http.MethodPost, path, map[string]any{}, nil)
	return err
}

func (s *SocialClient) SetOnlineStatus(ctx context.Context, status OnlineStatus) error {
	switch status {
	case StatusOnline, StatusBusy, StatusOffline:
	default:
		return fmt.Errorf("psn: invalid online status %q", status)
	}
	payload := map[string]string{"availability": string(status)}
	code, err := s.authedJSON(ctx, http.MethodPut, epPresenceWrite, payload, nil)
	if err != nil {
		if code == http.StatusForbidden || code == http.StatusNotFound || code == http.StatusMethodNotAllowed {
			return fmt.Errorf("%w (status %d)", ErrPresenceWriteUnsupported, code)
		}
		return err
	}
	return nil
}
