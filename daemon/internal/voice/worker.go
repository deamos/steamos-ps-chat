package voice

import "context"

type ParticipantState struct {
	AccountID string `json:"accountId"`
	OnlineID  string `json:"onlineId"`
	VolumePct int    `json:"volumePct"`
	Muted     bool   `json:"muted"`
	Speaking  bool   `json:"speaking"`
}

type VoiceState struct {
	Connected       bool               `json:"connected"`
	PartyID         string             `json:"partyId,omitempty"`
	SelfMuted       bool               `json:"selfMuted"`
	SelfSpeaking    bool               `json:"selfSpeaking"`
	SelfMicLevel    int                `json:"selfMicLevel"`
	NoiseGateDB     float64            `json:"noiseGateDb"`
	AudioMixBalance float64            `json:"audioMixBalance"`
	RejoinPartyID   string             `json:"rejoinPartyId,omitempty"`
	LastError       string             `json:"lastError,omitempty"`
	Participants    []ParticipantState `json:"participants"`
}

type VoiceEvent struct {
	Type    string `json:"type"`
	PartyID string `json:"partyId,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// VoiceWorker decouples the WebRTC transport from the rest of the sidecar
// so a Phase 0 Sony SFU incompatibility only requires swapping this worker.
type VoiceWorker interface {
	Join(ctx context.Context, partyID string) error
	Leave(ctx context.Context) error
	SetSelfMute(muted bool)
	SetNoiseGate(db float64)
	SetParticipantVolume(accountID string, pct int)
	SetParticipantMute(accountID string, muted bool)
	SetAudioMix(balance float64) error
	State() VoiceState
	Events() <-chan VoiceEvent
	Close() error
}

// Signaler abstracts PSN party RTC offer/answer exchange for unit testing and live PSN.
type Signaler interface {
	ExchangeSDP(ctx context.Context, partyID string, offerSDP string) (answerSDP string, err error)
	LeaveSession(ctx context.Context, partyID string) error
}

// AnswererSignaler is implemented by Sony's rtcBridge where Sony sends the Offer SDP
// and the local client responds with an Answer SDP.
type AnswererSignaler interface {
	FetchOffer(ctx context.Context, partyID string) (offerSDP string, err error)
	SubmitAnswer(ctx context.Context, partyID, answerSDP string) error
	LeaveSession(ctx context.Context, partyID string) error
}
