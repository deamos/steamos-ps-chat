package ipc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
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
	Disconnected          bool               `json:"disconnected"`
	PartySoundsEnabled    bool               `json:"partySoundsEnabled"`
	SettingsFilePath      string             `json:"settingsFilePath,omitempty"`
	Me                    *psn.SelfProfile   `json:"me,omitempty"`
	ActiveParty           *psn.PartySummary  `json:"activeParty,omitempty"`
	OnlineStatus          psn.OnlineStatus   `json:"onlineStatus"`
	PresenceWriteDegraded bool               `json:"presenceWriteDegraded"`
	Friends               []psn.Friend       `json:"friends"`
	OpenParties           []psn.PartySummary `json:"openParties"`
	PendingInvites        []psn.PartyInvite  `json:"pendingInvites"`
	Threads               []psn.ChatThread   `json:"threads"`
	ThreadsError          string             `json:"threadsError,omitempty"`
	AvatarCache           map[string]string  `json:"avatarCache,omitempty"`
	Voice                 voice.VoiceState   `json:"voice"`
}

type Server struct {
	deps Deps

	mu                    sync.RWMutex
	disconnected          bool
	partySoundsEnabled    bool
	onlineStatus          psn.OnlineStatus
	presenceWriteDegraded bool
	activeParty           *psn.PartySummary
	qrServer              *authweb.Server
	lastSentByGroup       map[string]time.Time
	cachedThreads         []psn.ChatThread
	cachedThreadsAt       time.Time
	threadsBackoffUntil   time.Time
	threadsBackoffStep    int
	myOnlineID            string
	avatarCache           map[string]string
	avatarCheckedAt       map[string]time.Time

	wsMu      sync.Mutex
	wsClients map[*websocket.Conn]struct{}
	upgrader  websocket.Upgrader
}

func NewServer(deps Deps) *Server {
	s := &Server{
		deps:               deps,
		partySoundsEnabled: true,
		onlineStatus:       psn.StatusOnline,
		lastSentByGroup:    make(map[string]time.Time),
		avatarCache:        make(map[string]string),
		avatarCheckedAt:    make(map[string]time.Time),
		wsClients:          make(map[*websocket.Conn]struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
	if deps.SettingsDir != "" {
		if cfg, err := psn.ReadSettingsFile(deps.SettingsDir); err == nil {
			s.disconnected = cfg.Disconnected
			s.partySoundsEnabled = cfg.PartySoundsEnabled()
		}
		if tc, ok := loadThreadsCache(deps.SettingsDir); ok {
			s.cachedThreads = tc.Threads
			s.cachedThreadsAt = tc.CachedAt
			if time.Now().Before(tc.ThreadsBackoffUntil) {
				s.threadsBackoffUntil = tc.ThreadsBackoffUntil
				s.threadsBackoffStep = tc.ThreadsBackoffStep
			}
		}
		s.avatarCache, s.avatarCheckedAt = loadAvatarCache(deps.SettingsDir)
	}
	if deps.Voice != nil {
		go s.forwardVoiceEvents()
	}
	return s
}

func (s *Server) playPartyChime(kind audio.ChimeKind) {
	s.mu.RLock()
	enabled := s.partySoundsEnabled
	s.mu.RUnlock()
	if !enabled {
		return
	}
	if pw, ok := s.deps.Audio.(*audio.PipeWireBridge); ok {
		pw.PlayChime(kind)
	}
}

func (s *Server) IsDisconnected() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.disconnected
}

func (s *Server) ActivePartyID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.activeParty == nil {
		return ""
	}
	return s.activeParty.ID
}

func (s *Server) MyOnlineID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.myOnlineID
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
	// Incoming chat message watcher: detects new messages on a rate-limit-friendly interval.
	go s.watchChatMessages(ctx)
	// Chat member avatar watcher: backfills missing avatars & refreshes stale (>24h) ones.
	go s.watchChatAvatars(ctx)
}

var retryAfterRe = regexp.MustCompile(`retry after ([0-9a-z]+)`)

const (
	threadsCacheTTL        = 5 * time.Minute
	threadsBackoffBase     = 60 * time.Second
	threadsBackoffMax      = 10 * time.Minute
	watchChatPollInterval  = 5 * time.Minute
	avatarBackfillInterval = 15 * time.Minute
	avatarRefreshInterval  = 24 * time.Hour
)

func (s *Server) watchChatAvatars(ctx context.Context) {
	// Wait briefly after startup so cachedThreads has time to populate first.
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.refreshChatAvatars(ctx)
			timer.Reset(avatarBackfillInterval)
		}
	}
}

func (s *Server) refreshChatAvatars(ctx context.Context) {
	s.mu.RLock()
	disc := s.disconnected
	threads := s.cachedThreads
	s.mu.RUnlock()
	if disc || s.deps.Social == nil || s.deps.Auth == nil || !s.deps.Auth.IsAuthenticated() || len(threads) == 0 {
		return
	}

	now := time.Now()
	s.mu.RLock()
	idsToFetch := make([]string, 0)
	seen := make(map[string]struct{})
	for _, t := range threads {
		limit := len(t.MemberAccountIDs)
		for i := 0; i < limit; i++ {
			accID := strings.TrimSpace(t.MemberAccountIDs[i])
			if accID == "" {
				continue
			}
			onlineKey := ""
			if i < len(t.Members) {
				onlineKey = strings.ToLower(strings.TrimSpace(t.Members[i]))
			}
			if onlineKey != "" {
				hasURL := s.avatarCache[onlineKey] != ""
				checkedAt := s.avatarCheckedAt[onlineKey]
				if hasURL && !checkedAt.IsZero() && now.Sub(checkedAt) < avatarRefreshInterval {
					continue
				}
			}
			if _, ok := seen[accID]; ok {
				continue
			}
			seen[accID] = struct{}{}
			idsToFetch = append(idsToFetch, accID)
		}
	}
	s.mu.RUnlock()
	if len(idsToFetch) == 0 {
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	fetched, err := s.deps.Social.GetAvatarsByAccountIDs(pollCtx, idsToFetch)
	if err != nil {
		log.Printf("[ipc] refreshChatAvatars failed: %v", err)
		return
	}

	checkedNow := time.Now()
	s.mu.Lock()
	if s.avatarCache == nil {
		s.avatarCache = make(map[string]string)
	}
	if s.avatarCheckedAt == nil {
		s.avatarCheckedAt = make(map[string]time.Time)
	}
	changed := false
	for k, v := range fetched {
		if k == "" || v == "" {
			continue
		}
		if s.avatarCache[k] != v {
			s.avatarCache[k] = v
			changed = true
		}
		s.avatarCheckedAt[k] = checkedNow
		changed = true
	}
	var urlsSnap map[string]string
	var checkedSnap map[string]time.Time
	if changed {
		urlsSnap = make(map[string]string, len(s.avatarCache))
		for k, v := range s.avatarCache {
			urlsSnap[k] = v
		}
		checkedSnap = make(map[string]time.Time, len(s.avatarCheckedAt))
		for k, t := range s.avatarCheckedAt {
			checkedSnap[k] = t
		}
	}
	s.mu.Unlock()
	if changed {
		saveAvatarCache(s.deps.SettingsDir, urlsSnap, checkedSnap)
	}
}

func (s *Server) recordThreadsError(source string, err error) {
	if err == nil {
		return
	}
	if !strings.Contains(err.Error(), "429") {
		log.Printf("[ipc] %s failed: %v", source, err)
		return
	}
	s.mu.Lock()
	step := s.threadsBackoffStep
	s.threadsBackoffStep++
	delay := threadsBackoffBase << step
	if delay > threadsBackoffMax || delay <= 0 {
		delay = threadsBackoffMax
	}
	if m := retryAfterRe.FindStringSubmatch(err.Error()); len(m) == 2 {
		if parsed, parseErr := time.ParseDuration(m[1]); parseErr == nil && parsed > delay {
			delay = parsed
			if delay > threadsBackoffMax {
				delay = threadsBackoffMax
			}
		}
	}
	s.threadsBackoffUntil = time.Now().Add(delay)
	snap := persistedThreadsCache{
		Threads:             s.cachedThreads,
		CachedAt:            s.cachedThreadsAt,
		ThreadsBackoffUntil: s.threadsBackoffUntil,
		ThreadsBackoffStep:  s.threadsBackoffStep,
	}
	s.mu.Unlock()
	saveThreadsCache(s.deps.SettingsDir, snap)
	log.Printf("[ipc] %s hit 429; backing off for %s (step %d): %v", source, delay, step+1, err)
}

func (s *Server) storeThreads(threads []psn.ChatThread) {
	now := time.Now()
	s.mu.Lock()
	s.cachedThreads = threads
	s.cachedThreadsAt = now
	s.threadsBackoffUntil = time.Time{}
	s.threadsBackoffStep = 0
	s.mu.Unlock()
	saveThreadsCache(s.deps.SettingsDir, persistedThreadsCache{
		Threads:  threads,
		CachedAt: now,
	})
}

func (s *Server) watchChatMessages(ctx context.Context) {
	ticker := time.NewTicker(watchChatPollInterval)
	defer ticker.Stop()
	var prevMod map[string]string
	var myOnlineID string

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.RLock()
			disc := s.disconnected
			backoff := s.threadsBackoffUntil
			lastFetch := s.cachedThreadsAt
			s.mu.RUnlock()
			if disc || s.deps.Chat == nil || s.deps.Auth == nil || !s.deps.Auth.IsAuthenticated() {
				prevMod = nil
				continue
			}
			if time.Now().Before(backoff) || (!lastFetch.IsZero() && time.Since(lastFetch) < threadsCacheTTL) {
				continue
			}
			pollCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			if myOnlineID == "" && s.deps.Social != nil {
				if me, err := s.deps.Social.GetMyProfile(pollCtx); err == nil && me.OnlineID != "" {
					myOnlineID = me.OnlineID
				}
			}
			threads, err := s.deps.Chat.ListThreads(pollCtx)
			if err != nil {
				s.recordThreadsError("watchChatMessages ListThreads", err)
				cancel()
				continue
			}
			s.storeThreads(threads)
			if prevMod == nil {
				prevMod = make(map[string]string, len(threads))
				for _, t := range threads {
					prevMod[t.GroupID] = t.LastModified
				}
				cancel()
				continue
			}
			for _, t := range threads {
				oldMod, existed := prevMod[t.GroupID]
				prevMod[t.GroupID] = t.LastModified
				if t.LastModified == "" || (existed && t.LastModified == oldMod) {
					continue
				}
				// Suppress toast if we just sent a message in this thread within the last 10s.
				s.mu.RLock()
				recentSelf := time.Since(s.lastSentByGroup[t.GroupID]) < 10*time.Second
				s.mu.RUnlock()
				if recentSelf {
					continue
				}
				sender := t.GroupName
				body := t.LastMessage
				if page, mErr := s.deps.Chat.GetMessages(pollCtx, t.GroupID, "", 1); mErr == nil && len(page.Messages) > 0 {
					latest := page.Messages[0]
					if myOnlineID != "" && strings.EqualFold(latest.SenderOnline, myOnlineID) {
						continue
					}
					if latest.SenderOnline != "" {
						sender = latest.SenderOnline
					}
					if latest.Body != "" {
						body = latest.Body
					}
				}
				if sender == "" && len(t.Members) > 0 {
					for _, m := range t.Members {
						if myOnlineID == "" || !strings.EqualFold(m, myOnlineID) {
							sender = m
							break
						}
					}
				}
				s.Broadcast(map[string]any{
					"type":    "message",
					"groupId": t.GroupID,
					"sender":  sender,
					"summary": body,
				})
			}
			cancel()
		}
	}
}

func (s *Server) watchActivePartyRoster(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	var prevMembers map[string]string
	missCount := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.RLock()
			ap := s.activeParty
			disc := s.disconnected
			s.mu.RUnlock()
			if disc || ap == nil || s.deps.Social == nil || s.deps.Auth == nil || !s.deps.Auth.IsAuthenticated() {
				prevMembers = nil
				missCount = 0
				continue
			}
			pollCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			parties, err := s.deps.Social.ListOpenParties(pollCtx)
			cancel()
			if err != nil {
				continue
			}
			found := false
			for _, p := range parties {
				if p.ID != ap.ID {
					continue
				}
				found = true
				missCount = 0
				curr := make(map[string]string, len(p.Members))
				var joined []string
				var left []string
				for _, m := range p.Members {
					curr[m.AccountID] = m.OnlineID
					if prevMembers != nil {
						if _, existed := prevMembers[m.AccountID]; !existed && m.OnlineID != "" {
							joined = append(joined, m.OnlineID)
						}
					}
				}
				if prevMembers != nil {
					for prevID, prevName := range prevMembers {
						if _, stillHere := curr[prevID]; !stillHere && prevName != "" {
							left = append(left, prevName)
						}
					}
				}
				changed := prevMembers == nil || len(curr) != len(prevMembers) || len(joined) > 0 || len(left) > 0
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
						s.playPartyChime(audio.ChimeJoin)
					} else if len(left) > 0 {
						summary = strings.Join(left, ", ") + " left your party"
						s.playPartyChime(audio.ChimeLeave)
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
			if !found {
				missCount++
				if missCount >= 2 {
					missCount = 0
					prevMembers = nil
					s.mu.Lock()
					if s.activeParty != nil && s.activeParty.ID == ap.ID {
						s.activeParty = nil
					}
					s.mu.Unlock()
					s.playPartyChime(audio.ChimeLeave)
					if s.deps.Voice != nil {
						go func() {
							bgCtx, c := context.WithTimeout(context.Background(), 4*time.Second)
							defer c()
							_ = s.deps.Voice.Leave(bgCtx)
						}()
					}
					s.Broadcast(map[string]any{
						"type":    "party_left",
						"partyId": ap.ID,
					})
				}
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
	mux.HandleFunc("POST /connection/disconnect", s.handleDisconnect)
	mux.HandleFunc("POST /connection/connect", s.handleConnect)
	mux.HandleFunc("PUT /presence", s.handlePresence)
	mux.HandleFunc("POST /parties", s.handleCreateParty)
	mux.HandleFunc("POST /parties/{id}/join", s.handleJoinParty)
	mux.HandleFunc("POST /parties/{id}/invite", s.handleInviteToParty)
	mux.HandleFunc("POST /parties/leave", s.handleLeaveParty)
	mux.HandleFunc("POST /invites/{id}/respond", s.handleRespondInvite)
	mux.HandleFunc("GET /chats/{id}/messages", s.handleGetMessages)
	mux.HandleFunc("POST /chats/{id}/messages", s.handleSendMessage)
	mux.HandleFunc("POST /chats/dm", s.handleCreateDM)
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
	if s.deps.Auth != nil && !s.deps.Auth.IsAuthenticated() && !s.IsDisconnected() && s.deps.SettingsDir != "" {
		_, _ = s.deps.Auth.TryAuthFromSettingsFile(r.Context(), s.deps.SettingsDir)
	}

	s.mu.RLock()
	st := AppState{
		Authenticated:         s.deps.Auth != nil && s.deps.Auth.IsAuthenticated(),
		Disconnected:          s.disconnected,
		PartySoundsEnabled:    s.partySoundsEnabled,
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
	if st.Authenticated && !st.Disconnected && s.deps.Social != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
		defer cancel()
		var (
			wg           sync.WaitGroup
			fetchMu      sync.Mutex
			myProfile    *psn.SelfProfile
			friends      []psn.Friend
			parties      []psn.PartySummary
			invites      []psn.PartyInvite
			threads      []psn.ChatThread
			threadsError string
		)

		wg.Add(4)
		go func() {
			defer wg.Done()
			if me, err := s.deps.Social.GetMyProfile(ctx); err == nil && me.OnlineID != "" {
				fetchMu.Lock()
				myProfile = &me
				fetchMu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if f, err := s.deps.Social.ListOnlineFriends(ctx); err == nil && f != nil {
				fetchMu.Lock()
				friends = f
				fetchMu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if p, err := s.deps.Social.ListOpenParties(ctx); err == nil && p != nil {
				fetchMu.Lock()
				parties = p
				fetchMu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if inv, err := s.deps.Social.ListPendingInvites(ctx); err == nil && inv != nil {
				fetchMu.Lock()
				invites = inv
				fetchMu.Unlock()
			}
		}()
		if s.deps.Chat != nil {
			s.mu.RLock()
			cached := s.cachedThreads
			cachedAt := s.cachedThreadsAt
			backoff := s.threadsBackoffUntil
			s.mu.RUnlock()

			fresh := cached != nil && time.Since(cachedAt) < threadsCacheTTL
			inBackoff := time.Now().Before(backoff)
			if fresh || inBackoff {
				threads = cached
				if inBackoff && len(cached) == 0 {
					rem := int(time.Until(backoff).Seconds()) + 1
					threadsError = fmt.Sprintf("Rate limited by PSN (429). Retrying in %ds.", rem)
				}
			} else {
				wg.Add(1)
				go func() {
					defer wg.Done()
					t, err := s.deps.Chat.ListThreads(ctx)
					if err != nil {
						s.recordThreadsError("ListThreads", err)
						fetchMu.Lock()
						threadsError = err.Error()
						fetchMu.Unlock()
						return
					}
					if t != nil {
						s.storeThreads(t)
						fetchMu.Lock()
						threads = t
						fetchMu.Unlock()
					}
				}()
			}
		}
		wg.Wait()

		if myProfile != nil {
			st.Me = myProfile
			st.OnlineStatus = myProfile.OnlineStatus
			if myProfile.OnlineID != "" {
				s.mu.Lock()
				s.myOnlineID = myProfile.OnlineID
				s.mu.Unlock()
			}
		}
		if friends != nil {
			st.Friends = friends
		}
		// Persist newly seen avatar URLs so offline friends & chat members retain avatars across restarts.
		now := time.Now()
		s.mu.Lock()
		if s.avatarCache == nil {
			s.avatarCache = make(map[string]string)
		}
		if s.avatarCheckedAt == nil {
			s.avatarCheckedAt = make(map[string]time.Time)
		}
		avatarChanged := false
		if myProfile != nil && myProfile.OnlineID != "" && myProfile.AvatarURL != "" {
			k := strings.ToLower(myProfile.OnlineID)
			if s.avatarCache[k] != myProfile.AvatarURL {
				s.avatarCache[k] = myProfile.AvatarURL
				avatarChanged = true
			}
			s.avatarCheckedAt[k] = now
		}
		for _, f := range friends {
			if f.OnlineID != "" && f.AvatarURL != "" {
				k := strings.ToLower(f.OnlineID)
				if s.avatarCache[k] != f.AvatarURL {
					s.avatarCache[k] = f.AvatarURL
					avatarChanged = true
				}
				s.avatarCheckedAt[k] = now
			}
		}
		var checkedSnap map[string]time.Time
		if len(s.avatarCache) > 0 {
			snap := make(map[string]string, len(s.avatarCache))
			for k, v := range s.avatarCache {
				snap[k] = v
			}
			st.AvatarCache = snap
		}
		if avatarChanged {
			checkedSnap = make(map[string]time.Time, len(s.avatarCheckedAt))
			for k, t := range s.avatarCheckedAt {
				checkedSnap[k] = t
			}
		}
		s.mu.Unlock()
		if avatarChanged {
			saveAvatarCache(s.deps.SettingsDir, st.AvatarCache, checkedSnap)
		}
		if parties != nil {
			filtered := make([]psn.PartySummary, 0, len(parties))
			for _, p := range parties {
				if st.ActiveParty != nil && p.ID == st.ActiveParty.ID {
					updated := p
					st.ActiveParty = &updated
					continue
				}
				filtered = append(filtered, p)
			}
			st.OpenParties = filtered
		}
		if invites != nil {
			myID := ""
			if st.Me != nil && st.Me.OnlineID != "" {
				myID = st.Me.OnlineID
			} else {
				myID = s.MyOnlineID()
			}
			activeID := ""
			if st.ActiveParty != nil {
				activeID = st.ActiveParty.ID
			}
			filtered := make([]psn.PartyInvite, 0, len(invites))
			for _, inv := range invites {
				if activeID != "" && inv.PartyID != "" && inv.PartyID == activeID {
					continue
				}
				if myID != "" && inv.FromOnlineID != "" && strings.EqualFold(inv.FromOnlineID, myID) {
					continue
				}
				filtered = append(filtered, inv)
			}
			st.PendingInvites = filtered
		}
		if threads != nil {
			st.Threads = threads
		} else {
			s.mu.RLock()
			cached := s.cachedThreads
			s.mu.RUnlock()
			if len(cached) > 0 {
				st.Threads = cached
			} else if threadsError != "" {
				st.ThreadsError = threadsError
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
			s.mu.Lock()
			s.disconnected = false
			s.mu.Unlock()
			if s.deps.SettingsDir != "" {
				_ = psn.UpdateSettingsFile(s.deps.SettingsDir, func(cfg *psn.SettingsFile) {
					cfg.LoggedOut = false
					cfg.Disconnected = false
				})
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
	s.mu.Lock()
	s.disconnected = false
	s.mu.Unlock()
	if s.deps.SettingsDir != "" {
		_ = psn.UpdateSettingsFile(s.deps.SettingsDir, func(cfg *psn.SettingsFile) {
			cfg.LoggedOut = false
			cfg.Disconnected = false
		})
	}
	s.Close()
	s.Broadcast(map[string]any{"type": "auth_changed", "authenticated": true})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
}

func (s *Server) handleSignOut(w http.ResponseWriter, r *http.Request) {
	s.Close()
	s.mu.Lock()
	s.activeParty = nil
	s.disconnected = false
	s.cachedThreads = nil
	s.cachedThreadsAt = time.Time{}
	s.threadsBackoffUntil = time.Time{}
	s.threadsBackoffStep = 0
	s.myOnlineID = ""
	s.avatarCache = make(map[string]string)
	s.avatarCheckedAt = make(map[string]time.Time)
	s.mu.Unlock()
	removeThreadsCache(s.deps.SettingsDir)
	removeAvatarCache(s.deps.SettingsDir)
	if s.deps.Voice != nil {
		_ = s.deps.Voice.Leave(r.Context())
	}
	_ = s.deps.Auth.SignOut()
	if s.deps.SettingsDir != "" {
		_ = psn.UpdateSettingsFile(s.deps.SettingsDir, func(cfg *psn.SettingsFile) {
			cfg.NPSSO = ""
			cfg.LoggedOut = true
			cfg.Disconnected = false
		})
	}
	s.Broadcast(map[string]any{"type": "auth_changed", "authenticated": false})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.disconnected = true
	s.cachedThreads = nil
	s.cachedThreadsAt = time.Time{}
	s.threadsBackoffUntil = time.Time{}
	s.threadsBackoffStep = 0
	partyID := ""
	if s.activeParty != nil {
		partyID = s.activeParty.ID
		s.activeParty = nil
	}
	s.mu.Unlock()
	if s.deps.SettingsDir != "" {
		_ = psn.UpdateSettingsFile(s.deps.SettingsDir, func(cfg *psn.SettingsFile) {
			cfg.Disconnected = true
		})
	}
	if s.deps.Voice != nil {
		if partyID == "" {
			partyID = s.deps.Voice.State().PartyID
		}
		_ = s.deps.Voice.Leave(r.Context())
	}
	if partyID != "" && s.deps.Social != nil {
		_ = s.deps.Social.LeaveParty(r.Context(), partyID)
	}
	s.Broadcast(map[string]any{"type": "connection_changed", "disconnected": true})
	writeJSON(w, http.StatusOK, map[string]any{"disconnected": true})
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.disconnected = false
	s.mu.Unlock()
	if s.deps.SettingsDir != "" {
		_ = psn.UpdateSettingsFile(s.deps.SettingsDir, func(cfg *psn.SettingsFile) {
			cfg.Disconnected = false
		})
	}
	s.Broadcast(map[string]any{"type": "connection_changed", "disconnected": false})
	writeJSON(w, http.StatusOK, map[string]any{"disconnected": false})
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
	s.playPartyChime(audio.ChimeJoin)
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
	s.playPartyChime(audio.ChimeJoin)
	if s.deps.Voice != nil {
		_ = s.deps.Voice.Join(r.Context(), party.ID)
	}
	writeJSON(w, http.StatusOK, party)
}

func (s *Server) handleInviteToParty(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		AccountIDs []string `json:"accountIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.AccountIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing accountIds"})
		return
	}
	if s.deps.Social == nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "social client unavailable"})
		return
	}
	if err := s.deps.Social.InviteToParty(r.Context(), id, body.AccountIDs); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLeaveParty(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	partyID := ""
	if s.activeParty != nil {
		partyID = s.activeParty.ID
		s.activeParty = nil
	}
	s.mu.Unlock()
	if s.deps.Voice != nil && partyID == "" {
		partyID = s.deps.Voice.State().PartyID
	}

	// Notify UI immediately so Leave Party feels instant, then complete remote HTTP DELETEs asynchronously.
	s.playPartyChime(audio.ChimeLeave)
	s.Broadcast(map[string]any{
		"type":    "party_left",
		"partyId": partyID,
	})
	go func(pid string) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if s.deps.Voice != nil {
			_ = s.deps.Voice.Leave(bgCtx)
		}
		if pid != "" && s.deps.Social != nil {
			_ = s.deps.Social.LeaveParty(bgCtx, pid)
		}
	}(partyID)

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
		s.playPartyChime(audio.ChimeJoin)
		_ = s.deps.Voice.Join(r.Context(), body.PartyID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateDM(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccountID string `json:"accountId"`
		OnlineID  string `json:"onlineId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.AccountID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing accountId"})
		return
	}
	groupID, err := s.deps.Chat.CreateDMGroup(r.Context(), body.AccountID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	// Optimistically insert the new DM into cachedThreads so it appears immediately
	// between 3m API refreshes without resetting cachedThreadsAt or 429 backoff.
	onlineID := strings.TrimSpace(body.OnlineID)
	s.mu.Lock()
	exists := false
	for _, t := range s.cachedThreads {
		if t.GroupID == groupID {
			exists = true
			break
		}
	}
	var snap *persistedThreadsCache
	if !exists {
		members := []string{}
		if onlineID != "" {
			members = append(members, onlineID)
		}
		thread := psn.ChatThread{
			GroupID:          groupID,
			Members:          members,
			MemberAccountIDs: []string{strings.TrimSpace(body.AccountID)},
			LastModified:     time.Now().UTC().Format(time.RFC3339),
		}
		s.cachedThreads = append([]psn.ChatThread{thread}, s.cachedThreads...)
		snap = &persistedThreadsCache{
			Threads:             s.cachedThreads,
			CachedAt:            s.cachedThreadsAt,
			ThreadsBackoffUntil: s.threadsBackoffUntil,
			ThreadsBackoffStep:  s.threadsBackoffStep,
		}
	}
	s.mu.Unlock()
	if snap != nil {
		saveThreadsCache(s.deps.SettingsDir, *snap)
	}
	writeJSON(w, http.StatusOK, map[string]any{"groupId": groupID})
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
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid message"})
		return
	}
	if err := s.deps.Chat.SendMessage(r.Context(), id, body.Body); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	now := time.Now()
	s.mu.Lock()
	s.lastSentByGroup[id] = now
	var snap *persistedThreadsCache
	for i := range s.cachedThreads {
		if s.cachedThreads[i].GroupID == id {
			s.cachedThreads[i].LastMessage = strings.TrimSpace(body.Body)
			s.cachedThreads[i].LastModified = now.UTC().Format(time.RFC3339)
			snap = &persistedThreadsCache{
				Threads:             s.cachedThreads,
				CachedAt:            s.cachedThreadsAt,
				ThreadsBackoffUntil: s.threadsBackoffUntil,
				ThreadsBackoffStep:  s.threadsBackoffStep,
			}
			break
		}
	}
	s.mu.Unlock()
	if snap != nil {
		saveThreadsCache(s.deps.SettingsDir, *snap)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStartGroupVoice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.deps.Social == nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "social client unavailable"})
		return
	}

	var matched *psn.ChatThread
	s.mu.RLock()
	for i := range s.cachedThreads {
		if s.cachedThreads[i].GroupID == id {
			t := s.cachedThreads[i]
			matched = &t
			break
		}
	}
	inBackoff := time.Now().Before(s.threadsBackoffUntil)
	s.mu.RUnlock()
	if matched == nil && s.deps.Chat != nil && !inBackoff {
		lookupCtx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		threads, err := s.deps.Chat.ListThreads(lookupCtx)
		cancel()
		if err != nil {
			s.recordThreadsError("handleStartGroupVoice ListThreads", err)
		} else {
			s.storeThreads(threads)
			for i := range threads {
				if threads[i].GroupID == id {
					t := threads[i]
					matched = &t
					break
				}
			}
		}
	}

	var (
		party psn.PartySummary
		err   error
	)
	if matched != nil && matched.PartySessionID != "" {
		party, err = s.deps.Social.JoinParty(r.Context(), matched.PartySessionID)
	} else {
		var myAccountID, myOnlineID string
		if me, meErr := s.deps.Social.GetMyProfile(r.Context()); meErr == nil {
			myAccountID = me.AccountID
			myOnlineID = me.OnlineID
		}
		partyName := ""
		inviteIDs := make([]string, 0)
		if matched != nil {
			partyName = strings.TrimSpace(matched.GroupName)
			for _, accID := range matched.MemberAccountIDs {
				if accID != "" && accID != myAccountID {
					inviteIDs = append(inviteIDs, accID)
				}
			}
			if partyName == "" {
				others := make([]string, 0, len(matched.Members))
				for _, m := range matched.Members {
					if m != "" && !strings.EqualFold(m, myOnlineID) {
						others = append(others, m)
					}
				}
				partyName = strings.Join(others, ", ")
			}
		}
		party, err = s.deps.Social.CreateParty(r.Context(), partyName, false, inviteIDs)
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	party.GroupID = id
	s.mu.Lock()
	s.activeParty = &party
	s.mu.Unlock()
	s.playPartyChime(audio.ChimeJoin)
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
		InputID            string `json:"inputId"`
		OutputID           string `json:"outputId"`
		MicAGCLocked       *bool  `json:"micAgcLocked"`
		PartySoundsEnabled *bool  `json:"partySoundsEnabled"`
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
	if body.PartySoundsEnabled != nil {
		val := *body.PartySoundsEnabled
		s.mu.Lock()
		s.partySoundsEnabled = val
		s.mu.Unlock()
		if s.deps.SettingsDir != "" {
			_ = psn.UpdateSettingsFile(s.deps.SettingsDir, func(cfg *psn.SettingsFile) {
				v := val
				cfg.PartySounds = &v
			})
		}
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
