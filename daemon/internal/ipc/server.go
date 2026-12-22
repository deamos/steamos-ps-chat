package ipc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/davidlockwood/ps5_chat/daemon/internal/authweb"
	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
	"github.com/gorilla/websocket"
)

type Deps struct {
	Secret      string
	SettingsDir string
	Auth        *psn.AuthManager
	Social      *psn.SocialClient
	Chat        *psn.ChatClient
	Events      *psn.EventStream
	Voice       voice.VoiceWorker
	Audio       audio.AudioBridge
}

type AppState struct {
	Authenticated         bool               `json:"authenticated"`
	SettingsFilePath      string             `json:"settingsFilePath,omitempty"`
	Me                    *psn.SelfProfile   `json:"me,omitempty"`
	ActiveParty           *psn.PartySummary  `json:"activeParty,omitempty"`
	OnlineStatus          psn.OnlineStatus   `json:"onlineStatus"`
	PresenceWriteDegraded bool               `json:"presenceWriteDegraded"`
	Friends               []psn.Friend       `json:"friends"`
	OpenParties           []psn.PartySummary `json:"openParties"`
	PendingInvites        []psn.PartyInvite  `json:"pendingInvites"`
	Threads               []psn.ChatThread   `json:"threads"`
	Voice                 voice.VoiceState   `json:"voice"`
}

type Server struct {
	deps Deps

	mu                    sync.RWMutex
	onlineStatus          psn.OnlineStatus
	presenceWriteDegraded bool
	activeParty           *psn.PartySummary
	qrServer              *authweb.Server

	wsMu      sync.Mutex
	wsClients map[*websocket.Conn]struct{}
	upgrader  websocket.Upgrader
}

func NewServer(deps Deps) *Server {
	s := &Server{
		deps:         deps,
		onlineStatus: psn.StatusOnline,
		wsClients:    make(map[*websocket.Conn]struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
	if deps.Voice != nil {
		go s.forwardVoiceEvents()
	}
	return s
}

func (s *Server) StartEvents(ctx context.Context) {
	if s.deps.Events != nil {
		if ch, err := s.deps.Events.Subscribe(ctx); err == nil {
			go func() {
				for ev := range ch {
					s.Broadcast(ev)
				}
			}()
		}
	}
	// Live active-party roster watcher: detects members joining/leaving every 4s.
	go s.watchActivePartyRoster(ctx)
}

func (s *Server) watchActivePartyRoster(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	var prevMembers map[string]string

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.RLock()
			ap := s.activeParty
			s.mu.RUnlock()
			if ap == nil || s.deps.Social == nil || s.deps.Auth == nil || !s.deps.Auth.IsAuthenticated() {
				prevMembers = nil
				continue
			}
			pollCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			parties, err := s.deps.Social.ListOpenParties(pollCtx)
			cancel()
			if err != nil {
				continue
			}
			for _, p := range parties {
				if p.ID != ap.ID {
					continue
				}
				curr := make(map[string]string, len(p.Members))
				var joined []string
				for _, m := range p.Members {
					curr[m.AccountID] = m.OnlineID
					if prevMembers != nil {
						if _, existed := prevMembers[m.AccountID]; !existed && m.OnlineID != "" {
							joined = append(joined, m.OnlineID)
						}
					}
				}
				changed := prevMembers == nil || len(curr) != len(prevMembers) || len(joined) > 0
				prevMembers = curr
				if changed {
					updated := p
					s.mu.Lock()
					if s.activeParty != nil && s.activeParty.ID == updated.ID {
						s.activeParty = &updated
					}
					s.mu.Unlock()
					summary := ""
					if len(joined) > 0 {
						summary = strings.Join(joined, ", ") + " joined your party"
					}
					s.Broadcast(map[string]any{
						"type":        "party_updated",
						"partyId":     updated.ID,
						"summary":     summary,
						"activeParty": updated,
					})
				}
				break
			}
		}
	}
}

func (s *Server) Close() {
	s.mu.Lock()
	if s.qrServer != nil {
		s.qrServer.Stop()
		s.qrServer = nil
	}
	s.mu.Unlock()

	s.wsMu.Lock()
	for c := range s.wsClients {
		_ = c.Close()
		delete(s.wsClients, c)
	}
	s.wsMu.Unlock()
}

func (s *Server) forwardVoiceEvents() {
	for ev := range s.deps.Voice.Events() {
		s.Broadcast(map[string]any{
			"type":    ev.Type,
			"partyId": ev.PartyID,
			"detail":  ev.Detail,
			"voice":   s.deps.Voice.State(),
		})
	}
}

func (s *Server) Broadcast(event any) {
	raw, err := json.Marshal(event)
	if err != nil {
		return
	}
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	for c := range s.wsClients {
		_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := c.WriteMessage(websocket.TextMessage, raw); err != nil {
			_ = c.Close()
			delete(s.wsClients, c)
		}
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /state", s.handleState)
	mux.HandleFunc("POST /auth/qr/start", s.handleQRStart)
	mux.HandleFunc("POST /auth/npsso", s.handleNPSSO)
	mux.HandleFunc("POST /auth/signout", s.handleSignOut)
	mux.HandleFunc("PUT /presence", s.handlePresence)
	mux.HandleFunc("POST /parties", s.handleCreateParty)
	mux.HandleFunc("POST /parties/{id}/join", s.handleJoinParty)
	mux.HandleFunc("POST /parties/leave", s.handleLeaveParty)
	mux.HandleFunc("POST /invites/{id}/respond", s.handleRespondInvite)
	mux.HandleFunc("GET /chats/{id}/messages", s.handleGetMessages)
	mux.HandleFunc("POST /chats/{id}/messages", s.handleSendMessage)
	mux.HandleFunc("POST /chats/{id}/voice", s.handleStartGroupVoice)
	mux.HandleFunc("POST /voice/controls", s.handleVoiceControls)
	mux.HandleFunc("POST /audio/mix", s.handleAudioMix)
	mux.HandleFunc("GET /audio/devices", s.handleListAudioDevices)
	mux.HandleFunc("POST /audio/devices", s.handleSetAudioDevices)
	mux.HandleFunc("GET /ws", s.handleWS)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	if s.deps.Secret == "" {
		return false
	}
	want := "Bearer " + s.deps.Secret
	got := r.Header.Get("Authorization")
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	if s.deps.Auth != nil && !s.deps.Auth.IsAuthenticated() && s.deps.SettingsDir != "" {
		_, _ = s.deps.Auth.TryAuthFromSettingsFile(r.Context(), s.deps.SettingsDir)
	}

	s.mu.RLock()
	st := AppState{
		Authenticated:         s.deps.Auth != nil && s.deps.Auth.IsAuthenticated(),
		ActiveParty:           s.activeParty,
		OnlineStatus:          s.onlineStatus,
		PresenceWriteDegraded: s.presenceWriteDegraded,
		Friends:               []psn.Friend{},
		OpenParties:           []psn.PartySummary{},
		PendingInvites:        []psn.PartyInvite{},
		Threads:               []psn.ChatThread{},
	}
	if s.deps.SettingsDir != "" {
		st.SettingsFilePath = psn.SettingsFilePath(s.deps.SettingsDir)
	}
	s.mu.RUnlock()

	if s.deps.Voice != nil {
		st.Voice = s.deps.Voice.State()
	}
	if st.Voice.Participants == nil {
		st.Voice.Participants = []voice.ParticipantState{}
	}
	if st.Authenticated && s.deps.Social != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if me, err := s.deps.Social.GetMyProfile(ctx); err == nil && me.OnlineID != "" {
			st.Me = &me
			st.OnlineStatus = me.OnlineStatus
		}
		if friends, err := s.deps.Social.ListOnlineFriends(ctx); err == nil && friends != nil {
			st.Friends = friends
		}
		if parties, err := s.deps.Social.ListOpenParties(ctx); err == nil && parties != nil {
			filtered := make([]psn.PartySummary, 0, len(parties))
			for _, p := range parties {
				if st.ActiveParty != nil && p.ID == st.ActiveParty.ID {
					// Refresh activeParty member list & name from live party data.
					updated := p
					st.ActiveParty = &updated
					continue
				}
				filtered = append(filtered, p)
			}
			st.OpenParties = filtered
		}
		if invites, err := s.deps.Social.ListPendingInvites(ctx); err == nil && invites != nil {
			st.PendingInvites = invites
		}
		if s.deps.Chat != nil {
			if threads, err := s.deps.Chat.ListThreads(ctx); err == nil && threads != nil {
				st.Threads = threads
			}
		}
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleQRStart(w http.ResponseWriter, r *http.Request) {
	if s.deps.Auth != nil && s.deps.Auth.IsAuthenticated() {
		http.Error(w, "already authenticated", http.StatusConflict)
		return
	}
	s.mu.Lock()
	if s.qrServer != nil {
		s.qrServer.Stop()
	}
	srv, info, err := authweb.Start(authweb.Config{
		Timeout: 5 * time.Minute,
		OnNPSSO: func(ctx context.Context, npsso string) error {
			if _, err := s.deps.Auth.ExchangeNPSSO(ctx, npsso); err != nil {
				return err
			}
			s.Broadcast(map[string]any{"type": "auth_changed", "authenticated": true})
			return nil
		},
	})
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.qrServer = srv
	s.mu.Unlock()
	info.URL = info.URL + "/?t=" + info.Nonce
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleNPSSO(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NPSSO string `json:"npsso"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if _, err := s.deps.Auth.ExchangeNPSSO(r.Context(), body.NPSSO); err != nil {
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}
	s.Close()
	s.Broadcast(map[string]any{"type": "auth_changed", "authenticated": true})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
}

func (s *Server) handleSignOut(w http.ResponseWriter, r *http.Request) {
	s.Close()
	s.mu.Lock()
	s.activeParty = nil
	s.mu.Unlock()
	if s.deps.Voice != nil {
		_ = s.deps.Voice.Leave(r.Context())
	}
	_ = s.deps.Auth.SignOut()
	s.Broadcast(map[string]any{"type": "auth_changed", "authenticated": false})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status psn.OnlineStatus `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := s.deps.Social.SetOnlineStatus(r.Context(), body.Status); err != nil {
		if errors.Is(err, psn.ErrPresenceWriteUnsupported) {
			s.mu.Lock()
			s.presenceWriteDegraded = true
			s.mu.Unlock()
			writeJSON(w, http.StatusNotImplemented, map[string]any{
				"error":    "presence_write_unsupported",
				"degraded": true,
			})
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	s.mu.Lock()
	s.onlineStatus = body.Status
	s.presenceWriteDegraded = false
	s.mu.Unlock()
	s.Broadcast(map[string]any{"type": "presence_changed", "onlineStatus": body.Status})
	writeJSON(w, http.StatusOK, map[string]any{"onlineStatus": body.Status})
}

func (s *Server) handleCreateParty(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name             string   `json:"name"`
		Open             bool     `json:"open"`
		InviteAccountIDs []string `json:"inviteAccountIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	party, err := s.deps.Social.CreateParty(r.Context(), body.Name, body.Open, body.InviteAccountIDs)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	s.activeParty = &party
	s.mu.Unlock()
	// Auto-join voice session on newly created party (non-fatal if rtcBridge is not yet active).
	if s.deps.Voice != nil {
		_ = s.deps.Voice.Join(r.Context(), party.ID)
	}
	writeJSON(w, http.StatusOK, party)
}

func (s *Server) handleJoinParty(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	party, err := s.deps.Social.JoinParty(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	s.activeParty = &party
	s.mu.Unlock()
	if s.deps.Voice != nil {
		_ = s.deps.Voice.Join(r.Context(), party.ID)
	}
	writeJSON(w, http.StatusOK, party)
}

func (s *Server) handleLeaveParty(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	partyID := ""
	if s.activeParty != nil {
		partyID = s.activeParty.ID
		s.activeParty = nil
	}
	s.mu.Unlock()
	if s.deps.Voice != nil {
		if partyID == "" {
			partyID = s.deps.Voice.State().PartyID
		}
		_ = s.deps.Voice.Leave(r.Context())
	}
	if partyID != "" {
		_ = s.deps.Social.LeaveParty(r.Context(), partyID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRespondInvite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Accept  bool   `json:"accept"`
		PartyID string `json:"partyId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := s.deps.Social.RespondInvite(r.Context(), id, body.Accept); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if body.Accept && body.PartyID != "" && s.deps.Voice != nil {
		_ = s.deps.Voice.Join(r.Context(), body.PartyID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cursor := r.URL.Query().Get("cursor")
	page, err := s.deps.Chat.GetMessages(r.Context(), id, cursor, 30)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Body) == "" {
		http.Error(w, "invalid message", http.StatusBadRequest)
		return
	}
	if err := s.deps.Chat.SendMessage(r.Context(), id, body.Body); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStartGroupVoice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	party, err := s.deps.Chat.StartGroupVoice(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if s.deps.Voice != nil {
		_ = s.deps.Voice.Join(r.Context(), party.ID)
	}
	writeJSON(w, http.StatusOK, party)
}

func (s *Server) handleVoiceControls(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SelfMuted        *bool    `json:"selfMuted"`
		NoiseGateDB      *float64 `json:"noiseGateDb"`
		ParticipantID    string   `json:"participantId"`
		ParticipantVol   *int     `json:"participantVolumePct"`
		ParticipantMuted *bool    `json:"participantMuted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.SelfMuted != nil {
		s.deps.Voice.SetSelfMute(*body.SelfMuted)
	}
	if body.NoiseGateDB != nil {
		s.deps.Voice.SetNoiseGate(*body.NoiseGateDB)
	}
	if body.ParticipantID != "" && body.ParticipantVol != nil {
		s.deps.Voice.SetParticipantVolume(body.ParticipantID, *body.ParticipantVol)
	}
	if body.ParticipantID != "" && body.ParticipantMuted != nil {
		s.deps.Voice.SetParticipantMute(body.ParticipantID, *body.ParticipantMuted)
	}
	writeJSON(w, http.StatusOK, s.deps.Voice.State())
}

func (s *Server) handleAudioMix(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Balance float64 `json:"balance"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := s.deps.Voice.SetAudioMix(body.Balance); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Voice.State())
}

func (s *Server) handleListAudioDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.deps.Audio.ListDevices(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) handleSetAudioDevices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InputID      string `json:"inputId"`
		OutputID     string `json:"outputId"`
		MicAGCLocked *bool  `json:"micAgcLocked"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.InputID != "" {
		_ = s.deps.Audio.SetInputDevice(body.InputID)
	}
	if body.OutputID != "" {
		_ = s.deps.Audio.SetOutputDevice(body.OutputID)
	}
	if body.MicAGCLocked != nil {
		_ = s.deps.Audio.SetMicAGCLock(*body.MicAGCLocked)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.wsMu.Lock()
	s.wsClients[conn] = struct{}{}
	s.wsMu.Unlock()

	go func() {
		defer func() {
			s.wsMu.Lock()
			delete(s.wsClients, conn)
			s.wsMu.Unlock()
			_ = conn.Close()
		}()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
