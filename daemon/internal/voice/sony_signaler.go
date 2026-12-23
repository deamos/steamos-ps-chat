package voice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
)

const (
	epSessionV2    = "/api/sessionManager/v2/partySessions"
	epRTCBridge    = "/api/rtcBridge/v1/bridges"
	rtcTitleHeader = "X-PSN-RTC-TITLE-ID"
	rtcTitleValue  = "METROPOL_AND"
)

type SonyBridgeInfo struct {
	BridgeID    string `json:"bridgeId"`
	BridgeToken string `json:"bridgeToken"`
}

type SonyRTCSignaler struct {
	auth    *psn.AuthManager
	http    *psn.HTTPClient
	baseURL string

	mu           sync.Mutex
	activePeer   string
	activeBridge SonyBridgeInfo
	selfMeta     SelfPeerMeta
}

func NewSonyRTCSignaler(auth *psn.AuthManager, httpClient *psn.HTTPClient, baseURL string) *SonyRTCSignaler {
	if baseURL == "" {
		baseURL = psn.DefaultAPIBaseURL
	}
	if httpClient == nil {
		httpClient = psn.NewHTTPClient(nil)
	}
	return &SonyRTCSignaler{
		auth:    auth,
		http:    httpClient,
		baseURL: strings.TrimRight(baseURL, "/"),
	}
}

func (s *SonyRTCSignaler) doJSON(ctx context.Context, method, path string, extraHeaders map[string]string, body any, out any) (int, error) {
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
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(ctx, req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, fmt.Errorf("sony rtc %s %s: status %d", method, path, resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func (s *SonyRTCSignaler) rtcHeaders(bridge SonyBridgeInfo) map[string]string {
	h := map[string]string{rtcTitleHeader: rtcTitleValue}
	if bridge.BridgeToken != "" {
		h["X-PSN-BRIDGE-TOKEN"] = bridge.BridgeToken
	}
	return h
}

func (s *SonyRTCSignaler) createAndLinkBridge(ctx context.Context, partyID string) (SonyBridgeInfo, error) {
	var created struct {
		Bridge SonyBridgeInfo `json:"bridge"`
	}
	if _, err := s.doJSON(ctx, http.MethodPost, epRTCBridge, map[string]string{
		rtcTitleHeader: rtcTitleValue,
	}, map[string]any{}, &created); err != nil {
		return SonyBridgeInfo{}, fmt.Errorf("sony rtc: create voice bridge: %w", err)
	}
	if created.Bridge.BridgeID == "" || created.Bridge.BridgeToken == "" {
		return SonyBridgeInfo{}, fmt.Errorf("sony rtc: create voice bridge returned empty bridge")
	}
	partyHeaders := map[string]string{"X-PSN-SESSION-MANAGER-SESSION-IDS": partyID}
	linkPath := fmt.Sprintf("%s/%s/bridges", epSessionV2, url.PathEscape(partyID))
	if _, err := s.doJSON(ctx, http.MethodPost, linkPath, partyHeaders, map[string]any{
		"bridges": []SonyBridgeInfo{created.Bridge},
	}, nil); err != nil {
		return SonyBridgeInfo{}, fmt.Errorf("sony rtc: link voice bridge: %w", err)
	}
	return created.Bridge, nil
}

func (s *SonyRTCSignaler) mediaReqBody() map[string]any {
	return map[string]any{
		"mediaTypes": map[string]any{
			"application": map[string]any{"isRequired": true},
			"audio": map[string]any{
				"isRequired": true,
				"opus": []map[string]any{{
					"bitrate":       40,
					"channels":      1,
					"codec":         "CELT",
					"ptime":         40,
					"samplingRates": []int{16000},
				}},
			},
		},
	}
}

func (s *SonyRTCSignaler) createPeer(ctx context.Context, bridge SonyBridgeInfo, maxAttempts int) (string, string, int, error) {
	peerPath := fmt.Sprintf("%s/%s/peers?allow_duid_duplication=false&g=2", epRTCBridge, url.PathEscape(bridge.BridgeID))
	mediaReq := s.mediaReqBody()

	var peerResp struct {
		Peer struct {
			PeerID string `json:"peerId"`
			Offer  struct {
				SDP string `json:"sdp"`
			} `json:"offer"`
		} `json:"peer"`
	}

	var lastErr error
	lastCode := 0
	for attempt := 0; attempt < maxAttempts; attempt++ {
		code, err := s.doJSON(ctx, http.MethodPost, peerPath, s.rtcHeaders(bridge), mediaReq, &peerResp)
		lastCode = code
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = err
		if code != http.StatusNotFound {
			break
		}
		select {
		case <-ctx.Done():
			return "", "", code, ctx.Err()
		case <-time.After(1000 * time.Millisecond):
		}
	}
	if lastErr != nil {
		return "", "", lastCode, lastErr
	}
	if peerResp.Peer.PeerID == "" || peerResp.Peer.Offer.SDP == "" {
		return "", "", http.StatusBadGateway, fmt.Errorf("sony rtc: missing peerId or offer SDP")
	}
	return peerResp.Peer.PeerID, peerResp.Peer.Offer.SDP, http.StatusOK, nil
}

type partyMemberRecord struct {
	AccountID          string `json:"accountId"`
	DeviceUniqueID     string `json:"deviceUniqueId"`
	Platform           any    `json:"platform"`
	CustomData4        string `json:"customData4"`
	VoiceChatActivated *bool  `json:"voiceChatActivated"`
}

func decodePartyMembers(raw json.RawMessage) []partyMemberRecord {
	if len(raw) == 0 {
		return nil
	}
	var list []partyMemberRecord
	if err := json.Unmarshal(raw, &list); err == nil {
		return list
	}
	var wrapped struct {
		Players []partyMemberRecord `json:"players"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil {
		return wrapped.Players
	}
	return nil
}

func isMobilePlatform(p any) bool {
	switch v := p.(type) {
	case string:
		return v == "MOBILE_APP" || v == "100001"
	case float64:
		return int(v) == 100001
	case int:
		return v == 100001
	}
	return false
}

func decodeBridgePeerSlot(customData4, expectedBridgeID string) string {
	if customData4 == "" || expectedBridgeID == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(customData4)
	if err != nil {
		return ""
	}
	var slots []string
	if err := json.Unmarshal(decoded, &slots); err != nil || len(slots) <= 8 {
		return ""
	}
	parts := strings.Split(slots[8], "\n")
	if len(parts) != 2 || parts[0] != expectedBridgeID {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

// FetchOffer fetches (or creates + links) the party's active rtcBridge, activates
// voiceChatActivated on our party membership, creates a peer (recovering cleanly
// if an existing linked bridge is stale/404), and returns Sony's WebRTC Offer SDP.
func (s *SonyRTCSignaler) FetchOffer(ctx context.Context, partyID string) (string, error) {
	var partyResp struct {
		V2PartySessions []struct {
			SessionID string           `json:"sessionId"`
			Bridges   []SonyBridgeInfo `json:"bridges"`
			Members   json.RawMessage  `json:"members"`
		} `json:"v2PartySessions"`
		Bridges []SonyBridgeInfo `json:"bridges"`
		Members json.RawMessage  `json:"members"`
	}
	partyHeaders := map[string]string{"X-PSN-SESSION-MANAGER-SESSION-IDS": partyID}
	if _, err := s.doJSON(ctx, http.MethodGet, epSessionV2+"?view=v3", partyHeaders, nil, &partyResp); err != nil {
		return "", err
	}
	bridges := partyResp.Bridges
	members := decodePartyMembers(partyResp.Members)
	if len(partyResp.V2PartySessions) > 0 {
		if len(bridges) == 0 {
			bridges = partyResp.V2PartySessions[0].Bridges
		}
		if len(members) == 0 {
			members = decodePartyMembers(partyResp.V2PartySessions[0].Members)
		}
	}

	selfAcctID, _ := s.auth.AccountID(ctx)
	selfDUID := ""
	// Prefer our MOBILE_APP membership (critical if the same PSN account is also on PS5).
	for _, m := range members {
		if selfAcctID != "" && m.AccountID == selfAcctID && isMobilePlatform(m.Platform) && m.DeviceUniqueID != "" {
			selfDUID = m.DeviceUniqueID
			break
		}
	}
	if selfDUID == "" {
		for _, m := range members {
			if selfAcctID != "" && m.AccountID == selfAcctID && m.DeviceUniqueID != "" {
				selfDUID = m.DeviceUniqueID
				break
			}
		}
	}
	if selfDUID == "" {
		selfDUID = "ps5-chat-deck"
	}

	// Activate voice on our party membership before creating the rtcBridge peer.
	patchPath := fmt.Sprintf("%s/%s/members/me", epSessionV2, url.PathEscape(partyID))
	_, _ = s.doJSON(ctx, http.MethodPatch, patchPath, partyHeaders, map[string]any{
		"voiceChatActivated": true,
	}, nil)

	var bridge SonyBridgeInfo
	var peerID, offerSDP string
	var err error
	var code int

	if len(bridges) > 0 && bridges[0].BridgeID != "" {
		bridge = bridges[0]
		peerID, offerSDP, code, err = s.createPeer(ctx, bridge, 3)
		if err != nil && code == http.StatusNotFound {
			// Linked bridge on party is stale/expired; create and link a fresh bridge.
			fresh, bErr := s.createAndLinkBridge(ctx, partyID)
			if bErr == nil {
				bridge = fresh
				peerID, offerSDP, _, err = s.createPeer(ctx, bridge, 5)
			}
		}
	} else {
		bridge, err = s.createAndLinkBridge(ctx, partyID)
		if err != nil {
			return "", err
		}
		peerID, offerSDP, _, err = s.createPeer(ctx, bridge, 5)
	}
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	s.activePeer = peerID
	s.activeBridge = bridge
	s.selfMeta = SelfPeerMeta{
		PeerID:         peerID,
		BridgeID:       bridge.BridgeID,
		AccountID:      selfAcctID,
		DeviceUniqueID: selfDUID,
		Platform:       100001, // PlayStation App Android platform ID
	}
	s.mu.Unlock()
	return offerSDP, nil
}

func (s *SonyRTCSignaler) SelfMeta() SelfPeerMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selfMeta
}

func (s *SonyRTCSignaler) FetchRemotePeerIdentities(ctx context.Context, partyID string) (map[string]string, error) {
	s.mu.Lock()
	bridgeID := s.activeBridge.BridgeID
	selfDUID := s.selfMeta.DeviceUniqueID
	s.mu.Unlock()
	if bridgeID == "" {
		return nil, nil
	}
	var partyResp struct {
		V2PartySessions []struct {
			Members json.RawMessage `json:"members"`
		} `json:"v2PartySessions"`
		Members json.RawMessage `json:"members"`
	}
	partyHeaders := map[string]string{"X-PSN-SESSION-MANAGER-SESSION-IDS": partyID}
	if _, err := s.doJSON(ctx, http.MethodGet, epSessionV2+"?view=v3", partyHeaders, nil, &partyResp); err != nil {
		return nil, err
	}
	members := decodePartyMembers(partyResp.Members)
	if len(members) == 0 && len(partyResp.V2PartySessions) > 0 {
		members = decodePartyMembers(partyResp.V2PartySessions[0].Members)
	}
	out := make(map[string]string)
	for _, m := range members {
		if m.DeviceUniqueID == "" || m.DeviceUniqueID == selfDUID {
			continue
		}
		if m.VoiceChatActivated != nil && !*m.VoiceChatActivated {
			continue
		}
		if pid := decodeBridgePeerSlot(m.CustomData4, bridgeID); pid != "" {
			out[pid] = m.DeviceUniqueID
		}
	}
	return out, nil
}

func (s *SonyRTCSignaler) RefreshOffer(ctx context.Context, partyID string) (string, error) {
	s.mu.Lock()
	peerID := s.activePeer
	bridge := s.activeBridge
	s.mu.Unlock()
	if peerID == "" || bridge.BridgeID == "" {
		return "", fmt.Errorf("sony rtc: no active peer for offer refresh")
	}
	offerPath := fmt.Sprintf("%s/%s/peers/%s/offer", epRTCBridge, url.PathEscape(bridge.BridgeID), url.PathEscape(peerID))
	var resp struct {
		Offer struct {
			SDP string `json:"sdp"`
		} `json:"offer"`
	}
	if _, err := s.doJSON(ctx, http.MethodPost, offerPath, s.rtcHeaders(bridge), s.mediaReqBody(), &resp); err != nil {
		return "", err
	}
	if resp.Offer.SDP == "" {
		return "", fmt.Errorf("sony rtc: refresh offer returned empty SDP")
	}
	return resp.Offer.SDP, nil
}

func (s *SonyRTCSignaler) RegisterVoice(ctx context.Context, partyID string) error {
	s.mu.Lock()
	peerID := s.activePeer
	bridge := s.activeBridge
	s.mu.Unlock()
	if peerID == "" || bridge.BridgeID == "" {
		return fmt.Errorf("sony rtc: no active peer for voice registration")
	}
	partyHeaders := map[string]string{"X-PSN-SESSION-MANAGER-SESSION-IDS": partyID}
	patchPath := fmt.Sprintf("%s/%s/members/me", epSessionV2, url.PathEscape(partyID))
	_, _ = s.doJSON(ctx, http.MethodPatch, patchPath, partyHeaders, map[string]any{
		"voiceChatActivated": true,
	}, nil)
	_, err := s.doJSON(ctx, http.MethodPatch, patchPath, partyHeaders, map[string]any{
		"customData4": encodeBridgeMemberCustomData4(bridge.BridgeID, peerID),
	}, nil)
	return err
}

func encodeBridgeMemberCustomData4(bridgeID, peerID string) string {
	slot8 := ""
	if bridgeID != "" && peerID != "" {
		slot8 = bridgeID + "\n" + peerID
	}
	slots := []string{"", "", "1", "0", "6.2.0", "0", "0", "0", slot8, ""}
	raw, _ := json.Marshal(slots)
	return base64.StdEncoding.EncodeToString(raw)
}

func (s *SonyRTCSignaler) SubmitAnswer(ctx context.Context, partyID, answerSDP string) error {
	s.mu.Lock()
	peerID := s.activePeer
	bridge := s.activeBridge
	s.mu.Unlock()
	if peerID == "" || bridge.BridgeID == "" {
		return fmt.Errorf("sony rtc: no active peer for answer")
	}
	answerPath := fmt.Sprintf("%s/%s/peers/%s/answer", epRTCBridge, url.PathEscape(bridge.BridgeID), url.PathEscape(peerID))
	body := map[string]any{
		"answer": map[string]string{"sdp": answerSDP},
	}
	if _, err := s.doJSON(ctx, http.MethodPost, answerPath, s.rtcHeaders(bridge), body, nil); err != nil {
		return err
	}
	return nil
}

func (s *SonyRTCSignaler) ExchangeSDP(ctx context.Context, partyID string, offerSDP string) (string, error) {
	return "", nil
}

func (s *SonyRTCSignaler) LeaveSession(ctx context.Context, partyID string) error {
	s.mu.Lock()
	peerID := s.activePeer
	bridge := s.activeBridge
	s.activePeer = ""
	s.activeBridge = SonyBridgeInfo{}
	s.mu.Unlock()
	if peerID == "" || bridge.BridgeID == "" {
		return nil
	}
	delPath := fmt.Sprintf("%s/%s/peers/%s", epRTCBridge, url.PathEscape(bridge.BridgeID), url.PathEscape(peerID))
	_, err := s.doJSON(ctx, http.MethodDelete, delPath, s.rtcHeaders(bridge), nil, nil)
	return err
}
