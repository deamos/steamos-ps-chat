package psn

import "errors"

const DefaultAPIBaseURL = "https://m.np.playstation.com"

type OnlineStatus string

const (
	StatusOnline  OnlineStatus = "online"
	StatusBusy    OnlineStatus = "busy"
	StatusOffline OnlineStatus = "offline"
)

var ErrPresenceWriteUnsupported = errors.New("psn: online status write endpoint unsupported or rejected")

type SelfProfile struct {
	AccountID    string       `json:"accountId"`
	OnlineID     string       `json:"onlineId"`
	DisplayName  string       `json:"displayName,omitempty"`
	AvatarURL    string       `json:"avatarUrl,omitempty"`
	OnlineStatus OnlineStatus `json:"onlineStatus"`
}

type Friend struct {
	AccountID    string       `json:"accountId"`
	OnlineID     string       `json:"onlineId"`
	AvatarURL    string       `json:"avatarUrl,omitempty"`
	OnlineStatus OnlineStatus `json:"onlineStatus"`
	GameTitle    string       `json:"gameTitle,omitempty"`
	InParty      bool         `json:"inParty"`
	PartyID      string       `json:"partyId,omitempty"`
}

type PartyMember struct {
	AccountID string `json:"accountId"`
	OnlineID  string `json:"onlineId"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	IsHost    bool   `json:"isHost"`
	Muted     bool   `json:"muted"`
	Speaking  bool   `json:"speaking"`
}

type PartySummary struct {
	ID         string        `json:"partySessionId"`
	Name       string        `json:"partyName"`
	Joinable   bool          `json:"joinable"`
	MaxMembers int           `json:"maxMembers"`
	Members    []PartyMember `json:"members"`
	GroupID    string        `json:"groupId,omitempty"`
}

type PartyInvite struct {
	InviteID     string `json:"invitationId"`
	PartyID      string `json:"partySessionId"`
	PartyName    string `json:"partyName"`
	FromOnlineID string `json:"fromOnlineId"`
}

type ChatThread struct {
	GroupID          string   `json:"groupId"`
	GroupName        string   `json:"groupName"`
	Members          []string `json:"members"`
	MemberAccountIDs []string `json:"memberAccountIds,omitempty"`
	LastMessage      string   `json:"lastMessage,omitempty"`
	LastModified     string   `json:"lastModified,omitempty"`
	UnreadCount      int      `json:"unreadCount"`
	HasVoice         bool     `json:"hasVoice"`
	PartySessionID   string   `json:"partySessionId,omitempty"`
}

type ChatMessage struct {
	UID          string `json:"messageUid"`
	SenderID     string `json:"senderAccountId,omitempty"`
	SenderOnline string `json:"senderOnlineId"`
	MessageType  int    `json:"messageType"`
	Body         string `json:"body"`
	CreatedAt    string `json:"createdTimestamp"`
}

type MessagePage struct {
	Messages   []ChatMessage `json:"messages"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type PushEvent struct {
	Type    string `json:"type"`
	GroupID string `json:"groupId,omitempty"`
	PartyID string `json:"partyId,omitempty"`
	Summary string `json:"summary,omitempty"`
	Payload any    `json:"payload,omitempty"`
}
