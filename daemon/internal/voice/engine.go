package voice

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/webrtc/v4"
)

type pionLogCapture struct {
	mu      sync.Mutex
	entries []string
}

func (c *pionLogCapture) record(scope, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Ignore noisy mDNS/ICE state logs so DTLS/PC errors are never overwritten.
	if strings.Contains(msg, "mDNS") || strings.Contains(msg, "setting new connection state") {
		return
	}
	s := scope + ":" + msg
	log.Printf("[voice] pion %s", s)
	if len(s) > 120 {
		s = s[:120]
	}
	if len(c.entries) < 3 {
		c.entries = append(c.entries, s)
	} else {
		c.entries[2] = s
	}
}

func (c *pionLogCapture) Last() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.entries, " | ")
}

func (c *pionLogCapture) NewLogger(scope string) logging.LeveledLogger {
	return &pionScopeLogger{cap: c, scope: scope}
}

type pionScopeLogger struct {
	cap   *pionLogCapture
	scope string
}

func (l *pionScopeLogger) Trace(string)         {}
func (l *pionScopeLogger) Tracef(string, ...any) {}
func (l *pionScopeLogger) Debug(string)         {}
func (l *pionScopeLogger) Debugf(string, ...any) {}
func (l *pionScopeLogger) Info(msg string) {
	if strings.Contains(msg, "DTLS") || strings.Contains(msg, "Close") {
		l.cap.record(l.scope, msg)
	}
}
func (l *pionScopeLogger) Infof(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if strings.Contains(msg, "DTLS") || strings.Contains(msg, "Close") {
		l.cap.record(l.scope, msg)
	}
}
func (l *pionScopeLogger) Warn(msg string)                  { l.cap.record(l.scope, msg) }
func (l *pionScopeLogger) Warnf(format string, args ...any) { l.cap.record(l.scope, fmt.Sprintf(format, args...)) }
func (l *pionScopeLogger) Error(msg string)                 { l.cap.record(l.scope, msg) }
func (l *pionScopeLogger) Errorf(format string, args ...any) { l.cap.record(l.scope, fmt.Sprintf(format, args...)) }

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
	renegMu     sync.Mutex
	cfg         EngineConfig
	mixer       *audio.Mixer
	state       VoiceState
	pc          *webrtc.PeerConnection
	bridgeCtrl  *bridgeController
	gNet        *googNet
	logCap      *pionLogCapture
	aStats      *audioStats
	renegCount  int
	renegErr    string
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

	if e.bridgeCtrl != nil {
		e.bridgeCtrl.Close()
		e.bridgeCtrl = nil
	}
	if e.pc != nil {
		_ = e.pc.Close()
		e.pc = nil
	}
	if e.stopWatch != nil {
		e.stopWatch()
		e.stopWatch = nil
	}

	localUfrag := randIceToken(4)
	localPwd := randIceToken(22)

	logCap := &pionLogCapture{}
	se := webrtc.SettingEngine{}
	se.LoggerFactory = logCap
	se.SetICECredentials(localUfrag, localPwd)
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
	me := &webrtc.MediaEngine{}
	if _, isAnswerer := e.cfg.Signaler.(AnswererSignaler); isAnswerer {
		// Match Sony rtcBridge / PartyBridge native opus/16000 PT 111 on both send (mid:0) and recv (mid:2).
		_ = me.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:  webrtc.MimeTypeOpus,
				ClockRate: 16000,
				Channels:  2,
			},
			PayloadType: 111,
		}, webrtc.RTPCodecTypeAudio)
	} else {
		_ = me.RegisterDefaultCodecs()
	}
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se), webrtc.WithMediaEngine(me))

	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: e.cfg.ICEServers})
	if err != nil {
		e.mu.Unlock()
		return fmt.Errorf("voice: create peer connection: %w", err)
	}

	trackClock := uint32(48000)
	if _, isAnswerer := e.cfg.Signaler.(AnswererSignaler); isAnswerer {
		trackClock = 16000
	}
	localTrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeOpus,
			ClockRate: trackClock,
			Channels:  2, // RFC 7587: WebRTC SDP advertises channels=2 even for mono Opus payloads
		},
		"audio",
		"ps-chat-mic",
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

	aStats := &audioStats{}
	e.aStats = aStats
	e.gNet = gNet
	e.logCap = logCap
	e.renegCount = 0
	e.renegErr = ""

	var iceCheckStart time.Time
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			log.Printf("[voice] local ICE gathering complete")
			return
		}
		log.Printf("[voice] local cand typ=%s addr=%s:%d", c.Typ.String(), c.Address, c.Port)
	})

	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		e.mu.Lock()
		isCurrent := e.pc == pc
		e.mu.Unlock()
		if !isCurrent {
			return
		}
		if state == webrtc.ICEConnectionStateChecking {
			iceCheckStart = time.Now()
		}
		if state == webrtc.ICEConnectionStateConnected {
			elapsed := ""
			if !iceCheckStart.IsZero() {
				elapsed = fmt.Sprintf(" elapsed=%s", time.Since(iceCheckStart).Round(time.Millisecond))
			}
			pairInfo := ""
			if sctp := pc.SCTP(); sctp != nil && sctp.Transport() != nil && sctp.Transport().ICETransport() != nil {
				if pair, err := sctp.Transport().ICETransport().GetSelectedCandidatePair(); err == nil && pair != nil && pair.Local != nil && pair.Remote != nil {
					pairInfo = fmt.Sprintf(" pair=local(%s %s:%d)->remote(%s %s:%d)",
						pair.Local.Typ.String(), pair.Local.Address, pair.Local.Port,
						pair.Remote.Typ.String(), pair.Remote.Address, pair.Remote.Port)
				}
			}
			log.Printf("[voice] ice state -> %s%s%s", state.String(), elapsed, pairInfo)
		} else {
			log.Printf("[voice] ice state -> %s", state.String())
		}
		if state == webrtc.ICEConnectionStateFailed {
			log.Printf("[voice] ICE failed for party %s", partyID)
			e.handleICEFailed(partyID, "Voice connection failed (check network/NAT)")
			return
		}
		e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		e.mu.Lock()
		isCurrent := e.pc == pc
		e.mu.Unlock()
		if !isCurrent {
			return
		}
		log.Printf("[voice] pc state -> %s", state.String())
		e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
	})

	pc.OnTrack(func(remoteTrack *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		log.Printf("[voice] OnTrack kind=%s codec=%s ssrc=%d stream=%q track=%q",
			remoteTrack.Kind(), remoteTrack.Codec().MimeType, remoteTrack.SSRC(), remoteTrack.StreamID(), remoteTrack.ID())
		if remoteTrack.Kind() == webrtc.RTPCodecTypeAudio {
			streamID := remoteTrack.StreamID()
			trackID := remoteTrack.ID()
			fallbackID := fmt.Sprintf("ssrc:%d", remoteTrack.SSRC())
			go startRemotePlayback(watchCtx, outputDev, pulseEnv, remoteTrack, aStats, func(speaking bool) {
				e.mu.Lock()
				bc := e.bridgeCtrl
				e.mu.Unlock()
				accID := ""
				if bc != nil {
					accID = bc.ResolveTrackAccountID(streamID, trackID)
				}
				if accID == "" {
					accID = fallbackID
				}
				e.setParticipantSpeaking(partyID, accID, speaking)
			})
		}
	})

	var bridgeCtrl *bridgeController
	if answerer, ok := e.cfg.Signaler.(AnswererSignaler); ok {
		ordered := true
		bridgeDC, err := pc.CreateDataChannel("bridge", &webrtc.DataChannelInit{Ordered: &ordered})
		if err != nil {
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: create bridge data channel: %w", err)
		}
		var onRegister func(ctx context.Context) error
		var onFetchPeers func(ctx context.Context) (map[string]string, error)
		if bcs, ok := answerer.(BridgeControlSignaler); ok {
			onRegister = func(regCtx context.Context) error {
				return bcs.RegisterVoice(regCtx, partyID)
			}
			onFetchPeers = func(fpCtx context.Context) (map[string]string, error) {
				return bcs.FetchRemotePeerIdentities(fpCtx, partyID)
			}
		}
		bridgeCtrl = newBridgeController(
			watchCtx,
			pc,
			bridgeDC,
			partyID,
			onRegister,
			func(updatedSDP string) {
				e.handleRenegotiate(watchCtx, pc, answerer, partyID, updatedSDP)
			},
			onFetchPeers,
			func() {
				e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
			},
		)

		if _, err := pc.AddTransceiverFromTrack(localTrack, webrtc.RTPTransceiverInit{
			Direction: webrtc.RTPTransceiverDirectionSendonly,
		}); err != nil {
			bridgeCtrl.Close()
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: add local audio transceiver: %w", err)
		}
		offerSDP, err := answerer.FetchOffer(ctx, partyID)
		if err != nil {
			bridgeCtrl.Close()
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: fetch sony offer: %w", err)
		}
		if bcs, ok := answerer.(BridgeControlSignaler); ok {
			bridgeCtrl.SetSelfMeta(bcs.SelfMeta())
		}
		repairedOffer := RepairSonyOfferSDP(offerSDP)
		log.Printf("[voice] initial offer media: %s", summarizeOfferMedia(repairedOffer))
		if gNet != nil {
			if pwd := extractRemoteIcePwd(repairedOffer); pwd != "" {
				gNet.SetRemoteIcePwd(pwd)
			}
			gNet.SetLocalIceCreds(localUfrag, localPwd, extractIceUfrag(repairedOffer))
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{
			Type: webrtc.SDPTypeOffer,
			SDP:  repairedOffer,
		}); err != nil {
			bridgeCtrl.Close()
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: set remote offer: %w", err)
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			bridgeCtrl.Close()
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: create answer: %w", err)
		}
		gatherComplete := webrtc.GatheringCompletePromise(pc)
		if err := pc.SetLocalDescription(answer); err != nil {
			bridgeCtrl.Close()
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
		adaptedAnswer := MungeSonyAnswerSDP(localSDP)
		if err := answerer.SubmitAnswer(ctx, partyID, adaptedAnswer); err != nil {
			bridgeCtrl.Close()
			cancel()
			_ = pc.Close()
			e.state.LastError = err.Error()
			e.mu.Unlock()
			return fmt.Errorf("voice: submit sony answer: %w", err)
		}
		bridgeCtrl.MarkAnswerSubmitted()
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

	e.pc = pc
	e.bridgeCtrl = bridgeCtrl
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
	}, localTrack, aStats)
	e.mu.Unlock()

	e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
	return nil
}

func (e *Engine) handleRenegotiate(ctx context.Context, pc *webrtc.PeerConnection, answerer AnswererSignaler, partyID, offerSDP string) {
	e.renegMu.Lock()
	defer e.renegMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if offerSDP == "" {
		bcs, ok := answerer.(BridgeControlSignaler)
		if !ok {
			return
		}
		refreshed, err := bcs.RefreshOffer(ctx, partyID)
		if err != nil || refreshed == "" {
			e.mu.Lock()
			if err != nil {
				e.renegErr = "ref:" + err.Error()
			}
			e.mu.Unlock()
			return
		}
		offerSDP = refreshed
	}
	repaired := RepairSonyOfferSDP(offerSDP)
	log.Printf("[voice] reneg offer media: %s", summarizeOfferMedia(repaired))
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: repaired}); err != nil {
		log.Printf("[voice] reneg SetRemoteDescription err: %v", err)
		e.mu.Lock()
		e.renegErr = "srd:" + err.Error()
		e.mu.Unlock()
		return
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		log.Printf("[voice] reneg CreateAnswer err: %v", err)
		e.mu.Lock()
		e.renegErr = "ans:" + err.Error()
		e.mu.Unlock()
		return
	}
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(ans); err != nil {
		log.Printf("[voice] reneg SetLocalDescription err: %v", err)
		e.mu.Lock()
		e.renegErr = "sld:" + err.Error()
		e.mu.Unlock()
		return
	}
	select {
	case <-gatherComplete:
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
		return
	}
	localSDP := ans.SDP
	if ld := pc.LocalDescription(); ld != nil && ld.SDP != "" {
		localSDP = ld.SDP
	}
	adapted := MungeSonyAnswerSDP(localSDP)
	log.Printf("[voice] reneg answer media: %s", summarizeOfferMedia(adapted))
	if err := answerer.SubmitAnswer(ctx, partyID, adapted); err != nil {
		log.Printf("[voice] reneg SubmitAnswer err: %v", err)
		e.mu.Lock()
		e.renegErr = "sub:" + err.Error()
		e.mu.Unlock()
		return
	}
	log.Printf("[voice] reneg answer submitted OK")
	e.mu.Lock()
	e.renegCount++
	e.renegErr = ""
	e.mu.Unlock()
	e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
}

func summarizeOfferMedia(sdp string) string {
	var parts []string
	for _, line := range strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "m=") ||
			strings.HasPrefix(line, "a=mid:") ||
			strings.HasPrefix(line, "a=rtpmap:") ||
			line == "a=sendonly" || line == "a=recvonly" || line == "a=sendrecv" || line == "a=inactive" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " | ")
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
	if e.bridgeCtrl != nil {
		e.bridgeCtrl.Close()
		e.bridgeCtrl = nil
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
	if e.bridgeCtrl != nil {
		e.bridgeCtrl.Close()
		e.bridgeCtrl = nil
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

func (e *Engine) setParticipantSpeaking(partyID, accountID string, speaking bool) {
	e.mu.Lock()
	if !e.state.Connected || e.state.PartyID != partyID {
		e.mu.Unlock()
		return
	}
	idx := -1
	for i := range e.state.Participants {
		if e.state.Participants[i].AccountID == accountID {
			idx = i
			break
		}
	}
	if idx == -1 {
		e.state.Participants = append(e.state.Participants, ParticipantState{
			AccountID: accountID,
			VolumePct: 100,
			Speaking:  speaking,
		})
	} else {
		if e.state.Participants[idx].Speaking == speaking {
			e.mu.Unlock()
			return
		}
		e.state.Participants[idx].Speaking = speaking
	}
	e.mu.Unlock()
	e.emit(VoiceEvent{Type: "voice_connected", PartyID: partyID})
}

func (e *Engine) State() VoiceState {
	e.mu.Lock()
	cp := e.state
	cp.Participants = make([]ParticipantState, len(e.state.Participants))
	copy(cp.Participants, e.state.Participants)
	pc := e.pc
	bc := e.bridgeCtrl
	gn := e.gNet
	lc := e.logCap
	st := e.aStats
	renCnt := e.renegCount
	renErr := e.renegErr
	e.mu.Unlock()

	if cp.Connected {
		iceSt, pcSt, sctpSt := "nil", "nil", "nil"
		if pc != nil {
			iceSt = pc.ICEConnectionState().String()
			pcSt = pc.ConnectionState().String()
			if sctp := pc.SCTP(); sctp != nil {
				sctpSt = sctp.State().String()
			}
		}
		parts := []string{fmt.Sprintf("ice=%s pc=%s sctp=%s", iceSt, pcSt, sctpSt)}
		if gn != nil {
			netDiag := fmt.Sprintf("g=%d ok=%d req=%d txOk=%d txD=%d rxD=%d",
				gn.PatchedCount(), gn.StunOKCount(), gn.RxReqCount(), gn.TxOkCount(), gn.TxDtlsCount(), gn.RxDtlsCount())
			if h := gn.FirstDtlsHex(); h != "" {
				netDiag += fmt.Sprintf(" rx1L=%d", gn.FirstRxDtlsLen())
			}
			if tx2 := gn.SecondTxDtlsHex(); tx2 != "" {
				netDiag += " tx2=" + tx2
			}
			if gn.TxOkCount() == 0 && gn.RxReqCount() > 0 {
				if rd := gn.LastReqDiag(); rd != "" {
					netDiag += " " + rd
				}
			}
			parts = append(parts, netDiag)
		}
		if lc != nil {
			if lm := lc.Last(); lm != "" {
				parts = append(parts, "log=["+lm+"]")
			}
		}
		if bc != nil {
			parts = append(parts, bc.DebugSummary())
		}
		if renCnt > 0 || renErr != "" {
			r := fmt.Sprintf("ren=%d", renCnt)
			if renErr != "" {
				r += "(" + renErr + ")"
			}
			parts = append(parts, r)
		}
		if st != nil {
			parts = append(parts, fmt.Sprintf("tx=%d trk=%d rx=%d", st.micTx.Load(), st.remoteTrks.Load(), st.rtpRx.Load()))
			if me := st.getMicErr(); me != "" {
				parts = append(parts, "mic="+me)
			}
			if se := st.getSpkErr(); se != "" {
				parts = append(parts, "spk="+se)
			}
		}
		cp.DebugStatus = strings.Join(parts, " ")
	}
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
