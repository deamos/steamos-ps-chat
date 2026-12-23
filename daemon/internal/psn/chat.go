package psn

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	epLoungeGroups     = "/api/gamingLoungeGroups/v1/members/me/groups"
	epLoungeGroupsRoot = "/api/gamingLoungeGroups/v1/groups"
)

// PSN gamingLoungeGroups messageType codes for media placeholder normalization.
const (
	msgTypeText       = 1
	msgTypeImage      = 3
	msgTypeVoiceClip  = 1011
	msgTypeSticker    = 1013
)

type ChatClient struct {
	auth    *AuthManager
	http    *HTTPClient
	baseURL string
}

func NewChatClient(auth *AuthManager, httpClient *HTTPClient, baseURL string) *ChatClient {
	if baseURL == "" {
		baseURL = DefaultAPIBaseURL
	}
	if httpClient == nil {
		httpClient = NewHTTPClient(nil)
	}
	return &ChatClient{
		auth:    auth,
		http:    httpClient,
		baseURL: strings.TrimRight(baseURL, "/"),
	}
}

func (c *ChatClient) authedJSON(ctx context.Context, method, path string, body any, out any) error {
	tok, err := c.auth.AccessToken(ctx)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(ctx, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("psn chat %s %s: status %d", method, path, resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (c *ChatClient) ListThreads(ctx context.Context) ([]ChatThread, error) {
	var resp struct {
		Groups []struct {
			GroupID           string `json:"groupId"`
			ModifiedTimestamp string `json:"modifiedTimestamp"`
			GroupName         struct {
				Value string `json:"value"`
			} `json:"groupName"`
			Members []struct {
				AccountID string `json:"accountId"`
				OnlineID  string `json:"onlineId"`
			} `json:"members"`
			MainThread struct {
				ExistsUnreadMessage bool `json:"existsUnreadMessage"`
				LatestMessage       struct {
					MessageType int    `json:"messageType"`
					Body        string `json:"body"`
				} `json:"latestMessage"`
			} `json:"mainThread"`
			PartySessions []struct {
				PartySessionID string `json:"partySessionId"`
				SessionID      string `json:"sessionId"`
			} `json:"partySessions"`
		} `json:"groups"`
	}
	path := epLoungeGroups + "?includeFields=groupName,groupIcon,members,mainThread,joinedTimestamp,modifiedTimestamp,isFavorite,existsNewArrival,partySessions&limit=50"
	if err := c.authedJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	threads := make([]ChatThread, 0, len(resp.Groups))
	for _, g := range resp.Groups {
		members := make([]string, 0, len(g.Members))
		memberIDs := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			if m.OnlineID != "" {
				members = append(members, m.OnlineID)
			}
			if m.AccountID != "" {
				memberIDs = append(memberIDs, m.AccountID)
			}
		}
		partySessionID := ""
		for _, ps := range g.PartySessions {
			if ps.PartySessionID != "" {
				partySessionID = ps.PartySessionID
				break
			}
			if ps.SessionID != "" {
				partySessionID = ps.SessionID
				break
			}
		}
		unread := 0
		if g.MainThread.ExistsUnreadMessage {
			unread = 1
		}
		threads = append(threads, ChatThread{
			GroupID:          g.GroupID,
			GroupName:        g.GroupName.Value,
			Members:          members,
			MemberAccountIDs: memberIDs,
			LastMessage:      NormalizeMessageBody(g.MainThread.LatestMessage.MessageType, g.MainThread.LatestMessage.Body),
			LastModified:     g.ModifiedTimestamp,
			UnreadCount:      unread,
			HasVoice:         len(g.PartySessions) > 0,
			PartySessionID:   partySessionID,
		})
	}
	return threads, nil
}

func (c *ChatClient) GetMessages(ctx context.Context, groupID, cursor string, limit int) (MessagePage, error) {
	if limit <= 0 {
		limit = 30
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		q.Set("before", cursor)
	}
	path := fmt.Sprintf("%s/%s/threads/%s/messages?%s", epLoungeGroups, url.PathEscape(groupID), url.PathEscape(groupID), q.Encode())
	var resp struct {
		Messages []struct {
			UID          string `json:"messageUid"`
			SenderOnline string `json:"senderOnlineId"`
			Sender       struct {
				AccountID string `json:"accountId"`
				OnlineID  string `json:"onlineId"`
			} `json:"sender"`
			MessageType int    `json:"messageType"`
			Body        string `json:"body"`
			CreatedAt   string `json:"createdTimestamp"`
		} `json:"messages"`
		Previous         string `json:"previous"`
		Next             string `json:"next"`
		ReachedEndOfPage bool   `json:"reachedEndOfPage"`
	}
	if err := c.authedJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return MessagePage{}, err
	}
	msgs := make([]ChatMessage, 0, len(resp.Messages))
	for _, m := range resp.Messages {
		onlineID := m.Sender.OnlineID
		if onlineID == "" {
			onlineID = m.SenderOnline
		}
		msgs = append(msgs, ChatMessage{
			UID:          m.UID,
			SenderID:     m.Sender.AccountID,
			SenderOnline: onlineID,
			MessageType:  m.MessageType,
			Body:         NormalizeMessageBody(m.MessageType, m.Body),
			CreatedAt:    m.CreatedAt,
		})
	}
	// Sony's gamingLoungeGroups returns "previous" for older-message cursor (?before=<previous>)
	// and sets reachedEndOfPage=true once the oldest message has been returned.
	olderCursor := ""
	if !resp.ReachedEndOfPage && len(msgs) > 0 {
		if resp.Previous != "" {
			olderCursor = resp.Previous
		} else if resp.Next != "" {
			olderCursor = resp.Next
		}
	}
	return MessagePage{
		Messages:   msgs,
		NextCursor: olderCursor,
	}, nil
}

func NormalizeMessageBody(msgType int, body string) string {
	switch msgType {
	case msgTypeImage:
		if strings.TrimSpace(body) == "" {
			return "[Image]"
		}
		return "[Image] " + body
	case msgTypeSticker:
		return "[Sticker]"
	case msgTypeVoiceClip:
		return "[Voice message]"
	case msgTypeText:
		return body
	default:
		if strings.TrimSpace(body) == "" {
			return "[Attachment]"
		}
		return body
	}
}

func (c *ChatClient) SendMessage(ctx context.Context, groupID, body string) error {
	body = strings.TrimSpace(body)
	if body == "" {
		return fmt.Errorf("psn chat: empty message body")
	}
	// Sony's gamingLoungeGroups POST endpoint uses /groups/{id}/threads/{id}/messages (no /members/me).
	path := fmt.Sprintf("%s/%s/threads/%s/messages", epLoungeGroupsRoot, url.PathEscape(groupID), url.PathEscape(groupID))
	payload := map[string]any{
		"messageType": msgTypeText,
		"body":        body,
	}
	return c.authedJSON(ctx, http.MethodPost, path, payload, nil)
}

func (c *ChatClient) CreateDMGroup(ctx context.Context, accountID string) (string, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return "", fmt.Errorf("psn chat: missing accountId")
	}
	payload := map[string]any{
		"invitees": []map[string]string{{"accountId": accountID}},
	}
	var resp struct {
		GroupID string `json:"groupId"`
	}
	if err := c.authedJSON(ctx, http.MethodPost, epLoungeGroupsRoot, payload, &resp); err != nil {
		return "", err
	}
	if resp.GroupID == "" {
		return "", fmt.Errorf("psn chat: empty groupId returned")
	}
	return resp.GroupID, nil
}

func (c *ChatClient) StartGroupVoice(ctx context.Context, groupID string) (PartySummary, error) {
	path := fmt.Sprintf("%s/%s/partySessions", epLoungeGroups, url.PathEscape(groupID))
	var out PartySummary
	if err := c.authedJSON(ctx, http.MethodPost, path, map[string]any{}, &out); err != nil {
		return PartySummary{}, err
	}
	out.GroupID = groupID
	return out, nil
}
