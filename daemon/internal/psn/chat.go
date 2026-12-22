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
	epLoungeGroups = "/api/gamingLoungeGroups/v1/members/me/groups"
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
		Groups []ChatThread `json:"groups"`
	}
	if err := c.authedJSON(ctx, http.MethodGet, epLoungeGroups+"?includeFields=groupName,members,lastMessage&limit=50", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Groups, nil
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
		Messages []ChatMessage `json:"messages"`
		Next     string        `json:"next"`
	}
	if err := c.authedJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return MessagePage{}, err
	}
	for i := range resp.Messages {
		resp.Messages[i].Body = NormalizeMessageBody(resp.Messages[i].MessageType, resp.Messages[i].Body)
	}
	return MessagePage{
		Messages:   resp.Messages,
		NextCursor: resp.Next,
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
	path := fmt.Sprintf("%s/%s/threads/%s/messages", epLoungeGroups, url.PathEscape(groupID), url.PathEscape(groupID))
	payload := map[string]any{
		"messageType": msgTypeText,
		"body":        body,
	}
	return c.authedJSON(ctx, http.MethodPost, path, payload, nil)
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
