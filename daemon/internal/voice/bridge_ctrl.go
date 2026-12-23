package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

type peerAnnouncement struct {
	sid     string
	options *webrtc.DataChannelInit
}

// bridgeController implements Sony's rtcBridge "bridge" DataChannel control plane
// and per-peer "<peerId>_0" participant handshakes (exact Role 1/2 hello +
// user_table_updated + setMediaPubSubPeers + offerUpdated renegotiation).
type bridgeController struct {
	mu      sync.Mutex
	ctx     context.Context
	pc      *webrtc.PeerConnection
	dc      *webrtc.DataChannel
	partyID string
	meta    SelfPeerMeta

	onRegister   func(ctx context.Context) error
	onOffer      func(offerSDP string) // empty string means offer:null -> RefreshOffer
	onFetchPeers func(ctx context.Context) (map[string]string, error)
	onChange     func()

	dcOpen           bool
	answerSubmitted  bool
	receivedFrame    bool
	bridgeRxFrames   int
	configured       bool
	floorAcked       bool
	capAcked         bool
	registered       bool
	regErr           string
	lastBridgeErr    string
	pubSubAcked      int
	nextReqID        int
	nextUserTableSeq int

	pendingReqs      map[int]string
	knownPeers       map[string]bool
	bridgeReadyPeers map[string]bool
	partReadyPeers   map[string]bool
	peerIdentities   map[string]string // remotePeerID -> deviceUniqueId
	peerAccounts     map[string]string // remotePeerID -> accountId
	announcements    map[string]peerAnnouncement
	announcements1   map[string]peerAnnouncement
	peerChannels     map[string]*peerCtrl
	peerData1        map[string]*webrtc.DataChannel
	lastPubSubKey    string
	routingInFlight  bool
	closed           bool
}

type peerCtrl struct {
	peerID      string
	role        int // 1: local < remote (waits for hello, replies hello); 2: local > remote (sends hello every 3s)
	dc          *webrtc.DataChannel
	dcOpen      bool
	remoteReady bool
	started     bool
	established bool
	sentTable   bool
	stopHello   context.CancelFunc
}

func newBridgeController(
	ctx context.Context,
	pc *webrtc.PeerConnection,
	dc *webrtc.DataChannel,
	partyID string,
	onRegister func(ctx context.Context) error,
	onOffer func(offerSDP string),
	onFetchPeers func(ctx context.Context) (map[string]string, error),
	onChange func(),
) *bridgeController {
	bc := &bridgeController{
		ctx:              ctx,
		pc:               pc,
		dc:               dc,
		partyID:          partyID,
		onRegister:       onRegister,
		onOffer:          onOffer,
		onFetchPeers:     onFetchPeers,
		onChange:         onChange,
		pendingReqs:      make(map[int]string),
		knownPeers:       make(map[string]bool),
		bridgeReadyPeers: make(map[string]bool),
		partReadyPeers:   make(map[string]bool),
		peerIdentities:   make(map[string]string),
		peerAccounts:     make(map[string]string),
		announcements:    make(map[string]peerAnnouncement),
		announcements1:   make(map[string]peerAnnouncement),
		peerChannels:     make(map[string]*peerCtrl),
		peerData1:        make(map[string]*webrtc.DataChannel),
	}

	dc.OnOpen(func() {
		log.Printf("[voice] bridge DC opened")
		bc.mu.Lock()
		bc.dcOpen = true
		bc.maybeStartConfigLocked()
		cb := bc.onChange
		bc.mu.Unlock()
		if cb != nil {
			cb()
		}
	})
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		bc.handleBridgeMessage(msg.Data)
	})
	pc.OnDataChannel(func(inDC *webrtc.DataChannel) {
		bc.handleIncomingDataChannel(inDC)
	})
	return bc
}

func (bc *bridgeController) SetSelfMeta(meta SelfPeerMeta) {
	bc.mu.Lock()
	bc.meta = meta
	bc.mu.Unlock()
}

// ResolveTrackAccountID maps a remote WebRTC audio track (by streamID / trackID)
// to a PSN accountId using peer metadata learned from rtcBridge events.
func (bc *bridgeController) ResolveTrackAccountID(streamID, trackID string) string {
	bc.mu.Lock()
	defer bc.mu.Unlock()
	for pid, accID := range bc.peerAccounts {
		if accID == "" {
			continue
		}
		if (streamID != "" && (strings.Contains(streamID, pid) || strings.Contains(streamID, accID))) ||
			(trackID != "" && (strings.Contains(trackID, pid) || strings.Contains(trackID, accID))) {
			return accID
		}
	}
	if len(bc.peerAccounts) == 1 {
		for _, accID := range bc.peerAccounts {
			if accID != "" {
				return accID
			}
		}
	}
	return ""
}

func (bc *bridgeController) MarkAnswerSubmitted() {
	bc.mu.Lock()
	bc.answerSubmitted = true
	bc.maybeStartConfigLocked()
	bc.mu.Unlock()
}

func (bc *bridgeController) DebugSummary() string {
	bc.mu.Lock()
	defer bc.mu.Unlock()
	dcStr := "wait"
	if bc.dcOpen {
		dcStr = "open"
	}
	cfg := 0
	if bc.floorAcked {
		cfg++
	}
	if bc.capAcked {
		cfg++
	}
	reg := "0"
	if bc.registered {
		reg = "1"
	}
	if bc.regErr != "" {
		reg = "err"
	}
	duidTag := "duid=ok"
	if bc.meta.DeviceUniqueID == "" || bc.meta.DeviceUniqueID == "ps-chat-deck" {
		duidTag = "duid=fb"
	}
	s := fmt.Sprintf("dc=%s/%d cfg=%d/2 reg=%s %s p=%d/%d/%d pub=%d",
		dcStr, bc.bridgeRxFrames, cfg, reg, duidTag,
		len(bc.bridgeReadyPeers), len(bc.peerChannels), len(bc.partReadyPeers), bc.pubSubAcked)
	if bc.lastBridgeErr != "" {
		s += " bErr=" + bc.lastBridgeErr
	}
	return s
}

func (bc *bridgeController) Close() {
	bc.mu.Lock()
	bc.closed = true
	for _, p := range bc.peerChannels {
		if p.stopHello != nil {
			p.stopHello()
		}
		if p.dc != nil {
			_ = p.dc.Close()
		}
	}
	for _, dc1 := range bc.peerData1 {
		if dc1 != nil {
			_ = dc1.Close()
		}
	}
	bc.peerData1 = make(map[string]*webrtc.DataChannel)
	bc.peerChannels = make(map[string]*peerCtrl)
	bc.mu.Unlock()
}

func participantRole(localIdentity, remoteIdentity string) int {
	if localIdentity == "" || remoteIdentity == "" {
		return 2
	}
	if strings.ToLower(localIdentity) < strings.ToLower(remoteIdentity) {
		return 1
	}
	return 2
}

func bridgeChannelOptions(channelType, reliabilityParam int) *webrtc.DataChannelInit {
	ordered := (channelType & 128) == 0
	init := &webrtc.DataChannelInit{Ordered: &ordered}
	if reliabilityParam < 0 {
		reliabilityParam = 0
	}
	if reliabilityParam > 65535 {
		reliabilityParam = 65535
	}
	val := uint16(reliabilityParam)
	switch channelType & 127 {
	case 1:
		init.MaxRetransmits = &val
	case 2:
		init.MaxPacketLifeTime = &val
	}
	return init
}

func (bc *bridgeController) sendBridgeRequestLocked(reqType string, payload map[string]any) int {
	if bc.closed || bc.dc == nil {
		return 0
	}
	bc.nextReqID++
	id := bc.nextReqID
	bc.pendingReqs[id] = reqType
	raw, err := json.Marshal(map[string]any{
		"category": "request",
		"type":     reqType,
		"id":       id,
		"payload":  payload,
	})
	if err != nil {
		return 0
	}
	// Sony's rtcBridge requires UTF-8 JSON text frames (PPID 51); binary frames are ignored.
	_ = bc.dc.SendText(string(raw))
	return id
}

func (bc *bridgeController) maybeStartConfigLocked() {
	if bc.closed || bc.configured || !bc.dcOpen || !bc.answerSubmitted || !bc.receivedFrame {
		return
	}
	bc.configured = true
	bc.sendBridgeRequestLocked("setFloorControlParameters", map[string]any{
		"algorithm":  "sieVadAudioLevelBased01",
		"parameters": map[string]any{"maxAudioStreams": 8},
	})
	bc.sendBridgeRequestLocked("setReceivingCapability", map[string]any{
		"receivingCapability": map[string]any{
			"audio": map[string]any{
				"opus": []map[string]any{
					{"codec": "CELT", "bitrate": 24},
					{"codec": "CELT", "bitrate": 40},
				},
			},
		},
	})
}

func (bc *bridgeController) startIdentityPoller() {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-bc.ctx.Done():
				return
			case <-ticker.C:
				bc.mu.Lock()
				closed := bc.closed
				bc.mu.Unlock()
				if closed {
					return
				}
				bc.refreshIdentitiesAsync()
			}
		}
	}()
}

func (bc *bridgeController) refreshIdentitiesAsync() {
	bc.mu.Lock()
	fn := bc.onFetchPeers
	closed := bc.closed
	bc.mu.Unlock()
	if closed || fn == nil {
		return
	}
	go func() {
		ids, err := fn(bc.ctx)
		if err != nil {
			log.Printf("[voice] FetchRemotePeerIdentities err: %v", err)
			return
		}
		bc.mu.Lock()
		if bc.closed {
			bc.mu.Unlock()
			return
		}
		added := 0
		for pid, duid := range ids {
			if pid != "" && pid != bc.meta.PeerID && duid != "" {
				if bc.peerIdentities[pid] != duid {
					added++
				}
				bc.peerIdentities[pid] = duid
				bc.knownPeers[pid] = true
			}
		}
		if added > 0 {
			log.Printf("[voice] remote peers discovered: %d (total known=%d)", added, len(bc.peerIdentities))
		}
		if bc.registered {
			for pid := range bc.peerIdentities {
				bc.connectPeerLocked(pid)
			}
			for pid := range bc.bridgeReadyPeers {
				bc.connectPeerLocked(pid)
			}
			for pid := range bc.announcements {
				bc.connectPeerLocked(pid)
			}
			bc.maybeSelectPeersLocked()
		}
		cb := bc.onChange
		bc.mu.Unlock()
		if cb != nil {
			cb()
		}
	}()
}

func (bc *bridgeController) handleBridgeMessage(data []byte) {
	var env struct {
		Category string `json:"category"`
		Type     string `json:"type"`
		ID       int    `json:"id"`
		Error    *struct {
			ID      int    `json:"id"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Payload struct {
			Offer *struct {
				SDP string `json:"sdp"`
			} `json:"offer"`
			Peer *struct {
				PeerID            string   `json:"peerId"`
				AccountID         string   `json:"accountId"`
				DataChannelLabels []string `json:"dataChannelLabels"`
				DataChannel       *struct {
					SID                  string `json:"sid"`
					Label                string `json:"label"`
					ChannelType          int    `json:"channelType"`
					ReliabilityParameter int    `json:"reliabilityParameter"`
				} `json:"dataChannel"`
			} `json:"peer"`
			OtherPeers []struct {
				PeerID    string `json:"peerId"`
				AccountID string `json:"accountId"`
			} `json:"otherPeers"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return
	}
	if env.Category != "response" && env.Type != "offerUpdated" {
		rawStr := string(data)
		if len(rawStr) > 240 {
			rawStr = rawStr[:240] + "..."
		}
		log.Printf("[voice] bridge rx: %s", rawStr)
	}

	bc.mu.Lock()
	if bc.closed {
		bc.mu.Unlock()
		return
	}
	bc.receivedFrame = true
	bc.bridgeRxFrames++
	if env.Type != "bridgeDeleted" {
		bc.maybeStartConfigLocked()
	}

	if env.Category == "response" {
		reqID := env.ID
		if env.Type == "error" && env.Error != nil {
			reqID = env.Error.ID
		}
		reqType := bc.pendingReqs[reqID]
		delete(bc.pendingReqs, reqID)
		log.Printf("[voice] bridge resp type=%s req=%s", env.Type, reqType)

		if env.Type != "error" {
			switch reqType {
			case "setFloorControlParameters":
				bc.floorAcked = true
			case "setReceivingCapability":
				bc.capAcked = true
			case "setMediaPubSubPeers":
				bc.routingInFlight = false
				bc.pubSubAcked++
				bc.maybeSelectPeersLocked()
			}
			if bc.floorAcked && bc.capAcked && !bc.registered {
				bc.registered = true
				onReg := bc.onRegister
				cb := bc.onChange
				bc.mu.Unlock()
				if cb != nil {
					cb()
				}
				if onReg != nil {
					go func() {
						if err := onReg(bc.ctx); err != nil {
							log.Printf("[voice] RegisterVoice err: %v", err)
							bc.mu.Lock()
							bc.regErr = err.Error()
							bc.mu.Unlock()
						} else {
							log.Printf("[voice] RegisterVoice OK")
						}
						bc.refreshIdentitiesAsync()
						bc.startIdentityPoller()
						bc.mu.Lock()
						if !bc.closed {
							for pid := range bc.peerIdentities {
								bc.connectPeerLocked(pid)
							}
							for pid := range bc.bridgeReadyPeers {
								bc.connectPeerLocked(pid)
							}
							for pid := range bc.announcements {
								bc.connectPeerLocked(pid)
							}
							bc.maybeSelectPeersLocked()
						}
						cb2 := bc.onChange
						bc.mu.Unlock()
						if cb2 != nil {
							cb2()
						}
					}()
				}
				return
			}
		} else {
			if env.Error != nil {
				bc.lastBridgeErr = reqType + ":" + env.Error.Code
			} else {
				bc.lastBridgeErr = reqType + ":err"
			}
			if reqType == "setMediaPubSubPeers" {
				bc.routingInFlight = false
			}
		}
		cb := bc.onChange
		bc.mu.Unlock()
		if cb != nil {
			cb()
		}
		return
	}

	needIdentRefresh := false
	switch env.Type {
	case "offerUpdated":
		sdp := ""
		if env.Payload.Offer != nil {
			sdp = env.Payload.Offer.SDP
		}
		log.Printf("[voice] bridge event offerUpdated hasSDP=%v", sdp != "")
		onOffer := bc.onOffer
		bc.mu.Unlock()
		if onOffer != nil {
			go onOffer(sdp)
		}
		return

	case "peerCreated":
		if env.Payload.Peer != nil && env.Payload.Peer.PeerID != "" && env.Payload.Peer.PeerID != bc.meta.PeerID {
			bc.knownPeers[env.Payload.Peer.PeerID] = true
			needIdentRefresh = true
		}

	case "peerDeleted":
		if env.Payload.Peer != nil && env.Payload.Peer.PeerID != "" && env.Payload.Peer.PeerID != bc.meta.PeerID {
			pid := env.Payload.Peer.PeerID
			delete(bc.knownPeers, pid)
			delete(bc.peerIdentities, pid)
			delete(bc.peerAccounts, pid)
			delete(bc.bridgeReadyPeers, pid)
			delete(bc.partReadyPeers, pid)
			delete(bc.announcements, pid)
			delete(bc.announcements1, pid)
			if dc1, ok := bc.peerData1[pid]; ok {
				if dc1 != nil {
					_ = dc1.Close()
				}
				delete(bc.peerData1, pid)
			}
			if pc, ok := bc.peerChannels[pid]; ok {
				if pc.stopHello != nil {
					pc.stopHello()
				}
				if pc.dc != nil {
					_ = pc.dc.Close()
				}
				delete(bc.peerChannels, pid)
			}
			bc.maybeSelectPeersLocked()
		}

	case "dataChannelCreated":
		otherCount := len(env.Payload.OtherPeers)
		evPeer := ""
		evLabel := ""
		if env.Payload.Peer != nil {
			evPeer = env.Payload.Peer.PeerID
			if env.Payload.Peer.DataChannel != nil {
				evLabel = env.Payload.Peer.DataChannel.Label
			}
		}
		log.Printf("[voice] bridge event dataChannelCreated peer=%s label=%q otherPeers=%d", evPeer, evLabel, otherCount)
		for _, op := range env.Payload.OtherPeers {
			if op.PeerID != "" && op.PeerID != bc.meta.PeerID {
				bc.knownPeers[op.PeerID] = true
				bc.bridgeReadyPeers[op.PeerID] = true
				if op.AccountID != "" {
					bc.peerAccounts[op.PeerID] = op.AccountID
				}
				if _, hasID := bc.peerIdentities[op.PeerID]; !hasID {
					needIdentRefresh = true
				}
				if bc.registered {
					bc.connectPeerLocked(op.PeerID)
				}
			}
		}
		if env.Payload.Peer != nil && env.Payload.Peer.PeerID != "" && env.Payload.Peer.DataChannel != nil {
			pid := env.Payload.Peer.PeerID
			ch := env.Payload.Peer.DataChannel
			label := ch.Label
			if pid != bc.meta.PeerID {
				bc.knownPeers[pid] = true
				if env.Payload.Peer.AccountID != "" {
					bc.peerAccounts[pid] = env.Payload.Peer.AccountID
				}
				if _, hasID := bc.peerIdentities[pid]; !hasID {
					needIdentRefresh = true
				}
				if label == "bridge" {
					bc.bridgeReadyPeers[pid] = true
					if bc.registered {
						bc.connectPeerLocked(pid)
					}
				} else if targetID, chNum, ok := parsePeerChannelLabel(label); ok && targetID == bc.meta.PeerID && chNum == 0 {
					bc.bridgeReadyPeers[pid] = true
					prev, hadPrev := bc.announcements[pid]
					bc.announcements[pid] = peerAnnouncement{
						sid:     ch.SID,
						options: bridgeChannelOptions(ch.ChannelType, ch.ReliabilityParameter),
					}
					if hadPrev && prev.sid != "" && ch.SID != "" && prev.sid != ch.SID {
						// Replacement stream announced; release stale channel.
						if old, ok := bc.peerChannels[pid]; ok {
							if old.stopHello != nil {
								old.stopHello()
							}
							if old.dc != nil {
								_ = old.dc.Close()
							}
							delete(bc.peerChannels, pid)
						}
					}
					if bc.registered {
						bc.connectPeerLocked(pid)
					}
				} else if targetID, chNum, ok := parsePeerChannelLabel(label); ok && targetID == bc.meta.PeerID && chNum == 1 {
					bc.bridgeReadyPeers[pid] = true
					bc.announcements1[pid] = peerAnnouncement{
						sid:     ch.SID,
						options: bridgeChannelOptions(ch.ChannelType, ch.ReliabilityParameter),
					}
					if bc.registered && bc.partReadyPeers[pid] {
						bc.ensurePeerDataChannel1Locked(pid)
					}
				}
			}
		}
		bc.maybeSelectPeersLocked()

	case "dataChannelDeleted":
		if env.Payload.Peer != nil && env.Payload.Peer.PeerID != "" && env.Payload.Peer.PeerID != bc.meta.PeerID {
			pid := env.Payload.Peer.PeerID
			for _, lbl := range env.Payload.Peer.DataChannelLabels {
				if lbl == "bridge" {
					delete(bc.bridgeReadyPeers, pid)
					delete(bc.partReadyPeers, pid)
				} else if targetID, chNum, ok := parsePeerChannelLabel(lbl); ok && targetID == bc.meta.PeerID && chNum == 0 {
					delete(bc.partReadyPeers, pid)
					delete(bc.announcements, pid)
				} else if targetID, chNum, ok := parsePeerChannelLabel(lbl); ok && targetID == bc.meta.PeerID && chNum == 1 {
					delete(bc.announcements1, pid)
				}
			}
			bc.maybeSelectPeersLocked()
		}
	}
	cb := bc.onChange
	bc.mu.Unlock()
	if needIdentRefresh {
		bc.refreshIdentitiesAsync()
	}
	if cb != nil {
		cb()
	}
}

func parsePeerChannelLabel(label string) (peerID string, chNum int, ok bool) {
	idx := strings.LastIndex(label, "_")
	if idx <= 0 || idx+1 >= len(label) {
		return "", 0, false
	}
	peerID = label[:idx]
	numStr := label[idx+1:]
	if numStr == "0" {
		return peerID, 0, true
	}
	if numStr == "1" {
		return peerID, 1, true
	}
	return "", 0, false
}

func (bc *bridgeController) handleIncomingDataChannel(inDC *webrtc.DataChannel) {
	if inDC == nil {
		return
	}
	pid, chNum, ok := parsePeerChannelLabel(inDC.Label())
	if !ok || pid == "" {
		return
	}
	bc.mu.Lock()
	if bc.closed || pid == bc.meta.PeerID {
		bc.mu.Unlock()
		return
	}
	if chNum == 1 {
		log.Printf("[voice] incoming peer DC %s_1", pid)
		bc.peerData1[pid] = inDC
		inDC.OnOpen(func() {
			log.Printf("[voice] peer DC %s_1 opened (incoming)", pid)
		})
		bc.mu.Unlock()
		return
	}
	if chNum != 0 {
		bc.mu.Unlock()
		return
	}
	bc.knownPeers[pid] = true
	bc.bridgeReadyPeers[pid] = true
	if existing, exists := bc.peerChannels[pid]; exists && existing.dc != nil && existing.dc.ReadyState() == webrtc.DataChannelStateOpen {
		bc.mu.Unlock()
		return
	}
	role := participantRole(bc.meta.DeviceUniqueID, bc.peerIdentities[pid])
	bc.bindPeerChannelLocked(pid, inDC, role)
	if _, announced := bc.announcements[pid]; announced {
		bc.peerChannels[pid].remoteReady = true
		bc.maybeStartHelloLocked(bc.peerChannels[pid])
	}
	bc.mu.Unlock()
}

func (bc *bridgeController) connectPeerLocked(pid string) {
	if bc.closed || !bc.registered || bc.pc == nil || pid == "" || pid == bc.meta.PeerID {
		return
	}
	ann, hasAnn := bc.announcements[pid]
	remoteDUID, hasDUID := bc.peerIdentities[pid]
	role := 2
	if hasDUID {
		role = participantRole(bc.meta.DeviceUniqueID, remoteDUID)
	}

	p, exists := bc.peerChannels[pid]
	if !exists || p.dc == nil || p.dc.ReadyState() == webrtc.DataChannelStateClosed {
		// Role 1 creates <peerId>_0 proactively; Role 2 waits for the remote announcement
		// and creates <peerId>_0 with the announced channelType/reliabilityParameter.
		if !hasAnn && !(hasDUID && role == 1) {
			return
		}
		var opts *webrtc.DataChannelInit
		if hasAnn && ann.options != nil {
			opts = ann.options
		} else {
			ordered := true
			maxRetrans := uint16(0)
			opts = &webrtc.DataChannelInit{
				Ordered:        &ordered,
				MaxRetransmits: &maxRetrans,
			}
		}
		dc, err := bc.pc.CreateDataChannel(pid+"_0", opts)
		if err != nil {
			log.Printf("[voice] CreateDataChannel(%s_0) err: %v", pid, err)
			return
		}
		log.Printf("[voice] created peer DC %s_0 (role=%d hasAnn=%v)", pid, role, hasAnn)
		bc.bindPeerChannelLocked(pid, dc, role)
		p = bc.peerChannels[pid]
	}

	if hasAnn {
		p.remoteReady = true
		bc.maybeStartHelloLocked(p)
	}
}

func (bc *bridgeController) bindPeerChannelLocked(pid string, dc *webrtc.DataChannel, role int) {
	if old, ok := bc.peerChannels[pid]; ok && old.stopHello != nil {
		old.stopHello()
	}
	p := &peerCtrl{
		peerID: pid,
		role:   role,
		dc:     dc,
	}
	bc.peerChannels[pid] = p

	dc.OnOpen(func() {
		log.Printf("[voice] peer DC %s_0 opened (role=%d)", pid, role)
		bc.mu.Lock()
		p.dcOpen = true
		bc.maybeStartHelloLocked(p)
		bc.mu.Unlock()
	})
	if dc.ReadyState() == webrtc.DataChannelStateOpen {
		p.dcOpen = true
	}

	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		isHello := string(msg.Data) == "hello"
		if !isHello {
			snippet := string(msg.Data)
			if len(snippet) > 180 {
				snippet = snippet[:180] + "..."
			}
			log.Printf("[voice] peer %s_0 rx (%d bytes): %s", pid, len(msg.Data), snippet)
		}
		bc.mu.Lock()
		if bc.closed {
			bc.mu.Unlock()
			return
		}
		// Role 2 accepts any first frame; Role 1 requires exact "hello" and replies "hello".
		shouldEstablish := p.role == 2 || isHello
		if p.role == 1 && isHello {
			_ = dc.Send([]byte("hello"))
		}
		var tablePayload []byte
		if shouldEstablish && !p.established {
			log.Printf("[voice] peer %s_0 established (role=%d isHello=%v)", pid, p.role, isHello)
			p.established = true
			if p.stopHello != nil {
				p.stopHello()
			}
		}
		if p.established && !p.sentTable {
			p.sentTable = true
			bc.nextUserTableSeq++
			tablePayload = bc.buildUserTableLocked(bc.nextUserTableSeq)
		}
		if p.established {
			bc.bridgeReadyPeers[pid] = true
			bc.partReadyPeers[pid] = true
			bc.ensurePeerDataChannel1Locked(pid)
			bc.maybeSelectPeersLocked()
		}
		cb := bc.onChange
		bc.mu.Unlock()

		if len(tablePayload) > 0 {
			log.Printf("[voice] sending user_table_updated to %s_0 (%d bytes)", pid, len(tablePayload))
			_ = dc.Send(tablePayload)
		}
		if cb != nil {
			cb()
		}
	})
}

// ensurePeerDataChannel1Locked pairs Sony's logical party data channel "<peerId>_1"
// (ordered=false, maxRetransmits=0) after channel 0 is established. PS5 drops a peer
// after 30s if channel 1 is never paired by the initiator (strcmp(local, remote) < 0).
func (bc *bridgeController) ensurePeerDataChannel1Locked(pid string) {
	if bc.closed || !bc.registered || bc.pc == nil || pid == "" || pid == bc.meta.PeerID {
		return
	}
	if existing, ok := bc.peerData1[pid]; ok && existing != nil && existing.ReadyState() != webrtc.DataChannelStateClosed {
		return
	}
	ann1, hasAnn1 := bc.announcements1[pid]
	remoteDUID := bc.peerIdentities[pid]
	// Case-sensitive comparison matching RtcGroupChat::Connection::onE2EConnection.
	isInitiator := bc.meta.DeviceUniqueID != "" && remoteDUID != "" && bc.meta.DeviceUniqueID < remoteDUID
	if !isInitiator && !hasAnn1 {
		return
	}
	var opts *webrtc.DataChannelInit
	if hasAnn1 && ann1.options != nil {
		opts = ann1.options
	} else {
		ordered := false
		maxRetrans := uint16(0)
		opts = &webrtc.DataChannelInit{
			Ordered:        &ordered,
			MaxRetransmits: &maxRetrans,
		}
	}
	dc1, err := bc.pc.CreateDataChannel(pid+"_1", opts)
	if err != nil {
		log.Printf("[voice] CreateDataChannel(%s_1) err: %v", pid, err)
		return
	}
	bc.peerData1[pid] = dc1
	log.Printf("[voice] created peer DC %s_1 (initiator=%v hasAnn=%v)", pid, isInitiator, hasAnn1)
	dc1.OnOpen(func() {
		log.Printf("[voice] peer DC %s_1 opened", pid)
	})
}

func (bc *bridgeController) maybeStartHelloLocked(p *peerCtrl) {
	if bc.closed || p == nil || p.started || !p.dcOpen || !p.remoteReady {
		return
	}
	p.started = true
	if p.role != 2 {
		// Role 1 waits for Role 2's "hello" before replying.
		return
	}
	helloCtx, cancelHello := context.WithCancel(bc.ctx)
	p.stopHello = cancelHello
	dc := p.dc
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		_ = dc.Send([]byte("hello"))
		for {
			select {
			case <-helloCtx.Done():
				return
			case <-ticker.C:
				bc.mu.Lock()
				done := bc.closed || p.established
				bc.mu.Unlock()
				if done {
					return
				}
				_ = dc.Send([]byte("hello"))
			}
		}
	}()
}

func (bc *bridgeController) buildUserTableLocked(seq int) []byte {
	acctID := bc.meta.AccountID
	if acctID == "" {
		return nil
	}
	platform := bc.meta.Platform
	if platform <= 0 {
		platform = 100001
	}
	ident := bc.meta.DeviceUniqueID
	if ident == "" {
		ident = "ps-chat-deck"
	}
	user := map[string]any{
		"account_id": acctID,
		"platform":   platform,
	}
	msg := map[string]any{
		"global_seq_num": seq,
		"type":           "user_table_updated",
		"peer": map[string]any{
			"peer_id":                   ident,
			"bridge_peer_id":            bc.meta.PeerID,
			"miranda_signaling_version": 2,
			"users":                     []any{user},
			"medias": []any{
				map[string]any{
					"user": user,
					"media_records": []any{
						map[string]any{
							"mid":              "",
							"media_identifier": "voice_chat",
						},
					},
					"msids": []string{""},
				},
			},
		},
	}
	raw, _ := json.Marshal(msg)
	return raw
}

func (bc *bridgeController) maybeSelectPeersLocked() {
	if bc.closed || !bc.registered || bc.routingInFlight {
		return
	}
	peers := make([]string, 0, len(bc.bridgeReadyPeers))
	for pid := range bc.bridgeReadyPeers {
		if bc.knownPeers[pid] && bc.partReadyPeers[pid] {
			peers = append(peers, pid)
		}
	}
	sort.Strings(peers)
	rawKey, _ := json.Marshal(peers)
	key := string(rawKey)
	if key == bc.lastPubSubKey || (len(peers) == 0 && bc.lastPubSubKey == "") {
		return
	}
	bc.lastPubSubKey = key
	bc.routingInFlight = true
	log.Printf("[voice] bridge setMediaPubSubPeers peers=%s", key)
	bc.sendBridgeRequestLocked("setMediaPubSubPeers", map[string]any{
		"mediaSubscriptionPeers": peers,
		"mediaPublishmentPeers":  peers,
	})
}
