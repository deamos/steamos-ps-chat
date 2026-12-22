package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

type EngineConfig struct {
	NowFunc           func() time.Time
	HeartbeatInterval time.Duration
	SuspendJumpThresh time.Duration
	Signaler          Signaler
	AudioBridge       audio.AudioBridge
	ICEServers        []webrtc.ICEServer
}

type Engine struct {
	mu          sync.Mutex
	cfg         EngineConfig
	mixer       *audio.Mixer
	state       VoiceState
	pc          *webrtc.PeerConnection
	events      chan VoiceEvent
	stopWatch   context.CancelFunc
	closed      bool
}

func NewEngine(cfg EngineConfig) *Engine {
	if cfg.NowFunc == nil {
		cfg.NowFunc = time.Now
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 2 * time.Second
	}
	if cfg.SuspendJumpThresh <= 0 {
		cfg.SuspendJumpThresh = 15 * time.Second
	}
	if cfg.AudioBridge == nil {
		cfg.AudioBridge = audio.NewPipeWireBridge(nil)
	}
	if len(cfg.ICEServers) == 0 {
		cfg.ICEServers = []webrtc.ICEServer{
			{URLs: []string{"stun:stun.l.google.com:19302", "stun:stun1.l.google.com:19302"}},
		}
	}
	return &Engine{
		cfg:    cfg,
		mixer:  audio.NewMixer(),
		events: make(chan VoiceEvent, 32),
		state: VoiceState{
			NoiseGateDB:     -45.0,
			AudioMixBalance: 0.5,
			Participants:    []ParticipantState{},
		},
	}
}

func (e *Engine) Join(ctx context.Context, partyID string) error {
	e.mu.Lock()

	if e.pc != nil {
		_ = e.pc.Close()
		e.pc = nil
	}
	if e.stopWatch != nil {
		e.stopWatch()
		e.stopWatch = nil
	}

	se := webrtc.SettingEngine{}
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	se.SetSTUNGatherTimeout(1500 * time.Millisecond)
	se.SetICEMaxBindingRequests(30)
	se.SetICETimeouts(20*time.Second, 30*time.Second, 1*time.Second)
	se.SetInterfaceFilter(func(iface string) bool {
		for _, skip := range []string{"lo", "docker", "br-", "veth", "virbr"} {
			if iface == skip || strings.HasPrefix(iface, skip) {
				return false
			}
		}
		return true
	})

	var gNet *googNet
	if gn, err := newGoogNet(); err == nil {
		gNet = gn
		se.SetNet(gn)
	}
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))

	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: e.cfg.ICEServers})
	if err != nil {
		e.mu.Unlock()
		return fmt.Errorf("voice: create peer connection: %w", err)
	}

	localTrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeOpus,
			ClockRate: 48000,
			Channels:  2, // RFC 7587: WebRTC SDP advertises opus/48000/2 even for mono Opus payloads
		},
		"audio",
		"ps5-chat-mic",
	)
	if err != nil {
		_ = pc.Close()
		e.mu.Unlock()
		return fmt.Errorf("voice: create local audio track: %w", err)
	}

	watchCtx, cancel := context.WithCancel(context.Background())

	var inputDev, outputDev string
	var pulseEnv []string
	if pw, ok := e.cfg.AudioBridge.(*audio.PipeWireBridge); ok {
		inputDev = pw.SelectedInput()
		outputDev = pw.SelectedOutput()
		pulseEnv = pw.PulseEnv()
	}

	pc.OnTrack(func(remoteTrack *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		if remoteTrack.Kind() == webrtc.RTPCodecTypeAudio {
			go startRemotePlayback(watchCtx, outputDev, pulseEnv, remoteTrack)
		}
	})

	var localCands, remoteCands int
	var offerDiag string
	if answerer, ok := e.cfg.Signaler.(AnswererSignaler); ok {
		pc.OnDataChannel(func(dc *webrtc.DataChannel) {
			if dc.Label() != "bridge" {
				return
			}
			var configured sync.Once
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				configured.Do(func() {
					// Sony rtcBridge requires floor control + receiving capability before forwarding audio.
					floorReq, _ := json.Marshal(map[string]any{
						"category": "request",
						"type":     "setFloorControlParameters",
						"id":       1,
						"payload": map[string]any{
							"algorithm":  "sieVadAudioLevelBased01",
							"parameters": map[string]any{"maxAudioStreams": 8},
						},
					})
					_ = dc.Send(floorReq)

					capReq, _ := json.Marshal(map[string]any{
						"category": "request",
						"type":     "setReceivingCapability",
						"id":       2,
						"payload": map[string]any{
							"receivingCapability": map[string]any{
								"audio": map[string]any{
									"opus": []map[string]any{
										{"codec": "CELT", "bitrate": 24},
										{"codec": "CELT", "bitrate": 40},
									},
								},
							},
						},
					})
					_ = dc.Send(capReq)
				})

				var env struct {
					Type    string `json:"type"`
					Payload struct {
						Offer *struct {
							SDP string `json:"sdp"`
						} `json:"offer"`
					} `json:"payload"`
				}
				if err := json.Unmarshal(msg.Data, &env); err == nil && env.Type == "offerUpdated" && env.Payload.Offer != nil && env.Payload.Offer.SDP != "" {
					go e.handleRenegotiate(watchCtx, pc, answerer, partyID, env.Payload.Offer.SDP)
				}
			})
		})

		offerSDP, err := answerer.FetchOffer(ctx, partyID)
		if err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: fetch sony offer: %w", err)
		}
		repairedOffer := RepairSonyOfferSDP(offerSDP)
		remoteCands = strings.Count(repairedOffer, "a=candidate:")
		offerDiag = summarizeOfferSDP(repairedOffer)
		if gNet != nil {
			if pwd := extractRemoteIcePwd(repairedOffer); pwd != "" {
				gNet.SetRemoteIcePwd(pwd)
			}
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{
			Type: webrtc.SDPTypeOffer,
			SDP:  repairedOffer,
		}); err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: set remote offer: %w", err)
		}
		if _, err := pc.AddTrack(localTrack); err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: add local audio track: %w", err)
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: create answer: %w", err)
		}
		gatherComplete := webrtc.GatheringCompletePromise(pc)
		if err := pc.SetLocalDescription(answer); err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: set local answer: %w", err)
		}
		// Gather ICE candidates briefly (<=1.5s) so SubmitAnswer reaches Sony before ICE checks exhaust.
		select {
		case <-gatherComplete:
		case <-time.After(1500 * time.Millisecond):
		case <-ctx.Done():
		}
		localSDP := answer.SDP
		if ld := pc.LocalDescription(); ld != nil && ld.SDP != "" {
			localSDP = ld.SDP
		}
		localCands = strings.Count(localSDP, "a=candidate:")
		adaptedAnswer := MungeSonyAnswerSDP(AdaptSonySDP(localSDP, SonySDPConfig{
			PreferActiveDTLS:  true,
			MaxAverageBitrate: 40000,
		}))
		if err := answerer.SubmitAnswer(ctx, partyID, adaptedAnswer); err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: submit sony answer: %w", err)
		}
	} else {
		if _, err := pc.AddTrack(localTrack); err != nil {
			cancel()
			_ = pc.Close()
			e.mu.Unlock()
			return fmt.Errorf("voice: add local audio track: %w", err)
		}
		offer, err := pc.CreateOffer(nil)
		if err != nil {
			cancel()
			_ = pc.Close()
			e.mu.Unlock()
			return fmt.Errorf("voice: create offer: %w", err)
		}
		if err := pc.SetLocalDescription(offer); err != nil {
			cancel()
			_ = pc.Close()
			e.mu.Unlock()
			return fmt.Errorf("voice: set local description: %w", err)
		}
		outboundSDP := AdaptSonySDP(offer.SDP, SonySDPConfig{
			PreferActiveDTLS:  false,
			MaxAverageBitrate: 64000,
		})

		if e.cfg.Signaler != nil {
			answerSDP, err := e.cfg.Signaler.ExchangeSDP(ctx, partyID, outboundSDP)
			if err != nil {
				cancel()
				_ = pc.Close()
				e.mu.Unlock()
				return fmt.Errorf("voice: signal exchange: %w", err)
			}
			if answerSDP != "" {
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{
					Type: webrtc.SDPTypeAnswer,
					SDP:  answerSDP,
				}); err != nil {
					cancel()
					_ = pc.Close()
					e.mu.Unlock()
					return fmt.Errorf("voice: set remote description: %w", err)
				}
			}
		}
	}

	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		if state == webrtc.ICEConnectionStateFailed {
			var patched, okCnt, errCnt int64
			if gNet != nil {
				patched = gNet.PatchedCount()
				okCnt = gNet.StunOKCount()
				errCnt = gNet.StunErrCount()
			}
			e.handleICEFailed(partyID, fmt.Sprintf("ICE failed (l=%d r=%d g=%d ok=%d err=%d %s)", localCands, remoteCands, patched, okCnt, errCnt, offerDiag))
		}
	})

	e.pc = pc
	e.state.Connected = true
	e.state.PartyID = partyID
	e.state.RejoinPartyID = ""
	e.state.LastError = ""

	e.stopWatch = cancel
	startNow := e.cfg.NowFunc()
	go e.watchSuspend(watchCtx, partyID, startNow)
	go startMicCapture(watchCtx, inputDev, pulseEnv, e.mixer, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.state.SelfMuted
	}, func(speaking bool, levelPct int) {
		e.mu.Lock()
		changed := e.state.SelfSpeaking != speaking || (e.state.SelfMicLevel/10 != levelPct/10)
		e.state.SelfSpeaking = speaking
		e.state.SelfMicLevel = levelPct
		e.mu.Unlock()
		if changed {
			e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
		}
	}, localTrack)
	e.mu.Unlock()

	e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
	return nil
}

func (e *Engine) handleRenegotiate(ctx context.Context, pc *webrtc.PeerConnection, answerer AnswererSignaler, partyID, offerSDP string) {
	repaired := RepairSonyOfferSDP(offerSDP)
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: repaired}); err != nil {
		return
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		return
	}
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(ans); err != nil {
		return
	}
	select {
	case <-gatherComplete:
	case <-time.After(4 * time.Second):
	case <-ctx.Done():
		return
	}
	localSDP := ans.SDP
	if ld := pc.LocalDescription(); ld != nil && ld.SDP != "" {
		localSDP = ld.SDP
	}
	adapted := MungeSonyAnswerSDP(AdaptSonySDP(localSDP, SonySDPConfig{
		PreferActiveDTLS:  true,
		MaxAverageBitrate: 40000,
	}))
	_ = answerer.SubmitAnswer(ctx, partyID, adapted)
}

func summarizeOfferSDP(sdp string) string {
	pwds := make(map[string]struct{})
	var cands []string
	iceLite := strings.Contains(sdp, "a=ice-lite")
	bundle := strings.Contains(sdp, "a=group:BUNDLE")
	for _, line := range strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "a=ice-pwd:") {
			pwds[strings.TrimPrefix(line, "a=ice-pwd:")] = struct{}{}
		}
		if strings.HasPrefix(line, "a=candidate:") && len(cands) < 3 {
			f := strings.Fields(line)
			if len(f) >= 8 {
				// proto/ip/port/type
				cands = append(cands, fmt.Sprintf("%s:%s:%s/%s", f[2], f[4], f[5], f[7]))
			}
		}
	}
	return fmt.Sprintf("lite=%v bdl=%v pwds=%d c=[%s]", iceLite, bundle, len(pwds), strings.Join(cands, ","))
}

func (e *Engine) handleICEFailed(partyID, reason string) {
	e.mu.Lock()
	if e.state.PartyID != partyID {
		e.mu.Unlock()
		return
	}
	if e.stopWatch != nil {
		e.stopWatch()
		e.stopWatch = nil
	}
	if e.pc != nil {
		_ = e.pc.Close()
		e.pc = nil
	}
	e.state.Connected = false
	e.state.SelfSpeaking = false
	e.state.SelfMicLevel = 0
	e.state.LastError = reason
	e.state.Participants = []ParticipantState{}
	e.mu.Unlock()

	e.emit(VoiceEvent{
		Type:    "voice_disconnected",
		PartyID: partyID,
		Detail:  "ice_failed",
	})
}

func (e *Engine) watchSuspend(ctx context.Context, partyID string, last time.Time) {
	ticker := time.NewTicker(e.cfg.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := e.cfg.NowFunc()
			// Strip monotonic reading via Round(0) so Linux S3/s2idle wall-clock jumps are detected.
			delta := now.Round(0).Sub(last.Round(0))
			last = now
			if delta >= e.cfg.SuspendJumpThresh {
				e.handleSuspendDisconnect(partyID)
				return
			}
		}
	}
}

func (e *Engine) handleSuspendDisconnect(partyID string) {
	e.mu.Lock()
	if e.pc != nil {
		_ = e.pc.Close()
		e.pc = nil
	}
	if e.stopWatch != nil {
		e.stopWatch()
		e.stopWatch = nil
	}
	e.state.Connected = false
	e.state.PartyID = ""
	e.state.RejoinPartyID = partyID
	e.state.Participants = []ParticipantState{}
	e.mu.Unlock()

	e.emit(VoiceEvent{
		Type:    "rejoin_available",
		PartyID: partyID,
		Detail:  "suspend_resume_detected",
	})
}

func (e *Engine) Leave(ctx context.Context) error {
	e.mu.Lock()
	partyID := e.state.PartyID
	if e.stopWatch != nil {
		e.stopWatch()
		e.stopWatch = nil
	}
	if e.pc != nil {
		_ = e.pc.Close()
		e.pc = nil
	}
	e.state.Connected = false
	e.state.PartyID = ""
	e.state.RejoinPartyID = ""
	e.state.Participants = []ParticipantState{}
	e.mu.Unlock()

	if partyID != "" && e.cfg.Signaler != nil {
		_ = e.cfg.Signaler.LeaveSession(ctx, partyID)
	}
	e.emit(VoiceEvent{Type: "voice_disconnected", PartyID: partyID})
	return nil
}

func (e *Engine) SetSelfMute(muted bool) {
	e.mu.Lock()
	e.state.SelfMuted = muted
	e.mu.Unlock()
}

func (e *Engine) SetNoiseGate(db float64) {
	e.mixer.SetNoiseGate(db)
	e.mu.Lock()
	e.state.NoiseGateDB = db
	e.mu.Unlock()
}

func (e *Engine) SetParticipantVolume(accountID string, pct int) {
	if pct < 0 {
		pct = 0
	}
	if pct > 200 {
		pct = 200
	}
	e.mixer.SetParticipantVolume(accountID, pct)
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.state.Participants {
		if e.state.Participants[i].AccountID == accountID {
			e.state.Participants[i].VolumePct = pct
		}
	}
}

func (e *Engine) SetParticipantMute(accountID string, muted bool) {
	e.mixer.SetParticipantMute(accountID, muted)
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.state.Participants {
		if e.state.Participants[i].AccountID == accountID {
			e.state.Participants[i].Muted = muted
		}
	}
}

func (e *Engine) SetAudioMix(balance float64) error {
	if balance < 0 {
		balance = 0
	}
	if balance > 1 {
		balance = 1
	}
	e.mu.Lock()
	e.state.AudioMixBalance = balance
	e.mu.Unlock()
	return e.cfg.AudioBridge.SetGameVoiceMix(balance)
}

func (e *Engine) State() VoiceState {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := e.state
	cp.Participants = make([]ParticipantState, len(e.state.Participants))
	copy(cp.Participants, e.state.Participants)
	return cp
}

func (e *Engine) Events() <-chan VoiceEvent { return e.events }

func (e *Engine) Close() error {
	_ = e.Leave(context.Background())
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.closed = true
		close(e.events)
	}
	return nil
}

func (e *Engine) emit(ev VoiceEvent) {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return
	}
	select {
	case e.events <- ev:
	default:
	}
}

type stubSignaler struct{}

func NewStubSignaler() Signaler { return stubSignaler{} }

func (stubSignaler) ExchangeSDP(ctx context.Context, partyID string, offerSDP string) (string, error) {
	return "", nil
}

func (stubSignaler) LeaveSession(ctx context.Context, partyID string) error { return nil }
