# PS5 Chat & Party Decky Plugin Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a SteamOS Decky Loader plugin (`ps5-chat`) with a SteamCord-inspired two-pane QAM UI and a lightweight Go (`pion/webrtc` + PipeWire) sidecar supporting PS5 text chat, party voice chat, open parties, pending invites, online friends, and online status switching, packaged as a self-contained GitHub Release ZIP.

**Architecture:** A React/TypeScript Decky QAM frontend (`@decky/ui`, `@decky/api`) communicates with a Python Decky supervisor (`main.py`), which spawns and proxies an authenticated loopback HTTP+WebSocket connection to a single compiled Linux `x86_64` Go sidecar (`bin/ps5-chat-daemon`). The Go sidecar owns encrypted PSN OAuth tokens, PSN social/chat/presence REST+WebSocket clients, a decoupled `VoiceWorker` (`pion/webrtc` + Sony SDP/role adapter), PipeWire audio I/O + Game/Voice stream mixing, and an ephemeral LAN QR login server.

**Tech Stack:** Go 1.22+ (`pion/webrtc/v4`, `nhooyr.io/websocket` or `gorilla/websocket`), Python 3.12 (`decky`, `aiohttp`, `pytest`), TypeScript/React (`@decky/ui`, `@decky/api`, Rollup, Vitest, pnpm), SteamOS PipeWire/WirePlumber (`wpctl`/`pactl` + audio capture/playback).

**Spec:** `docs/superpowers/specs/2026-12-22-ps5-chat-decky-plugin-design.md`

---

## Global Constraints

- Target OS is SteamOS / Linux `x86_64` with PipeWire + WirePlumber only for v1; all development commands run in WSL Ubuntu (`linux/amd64`).
- No WebRTC or `getUserMedia` in Decky's QAM CEF frontend; all voice & PSN networking lives in `bin/ps5-chat-daemon`.
- Sidecar RSS budget target is ~20–40 MB; zero Chromium/Electron dependencies.
- PSN `npsso`, `access_token`, and `refresh_token` must never appear in plaintext logs, frontend state, or IPC payloads; encrypt at rest with AES-256-GCM and `0600` key file in `DECKY_PLUGIN_SETTINGS_DIR`.
- Loopback IPC binds strictly to `127.0.0.1:<ephemeral>` with a per-session random bearer token.
- Voice engine must sit behind a decoupled `VoiceWorker` Go interface so a Phase 0 Sony SFU incompatibility only swaps the voice worker.
- Non-text PS5 chat attachments render as placeholders (`[Image]`, `[Sticker]`, `[Voice message]`) in v1; global in-game `/dev/input` PTT is out of scope for v1.
- Distribution is a self-contained GitHub Release ZIP bundling `dist/`, `main.py`, `plugin.json`, and `bin/ps5-chat-daemon` (no `remote_binary` hosting).
- First-run UI displays a ToS / burner-account warning; live PSN tests run exclusively against a secondary/burner account.

## Review Focus

1. **Corrupted or truncated encrypted vault file on disk** -> `vault.Load` returns `ErrVaultCorrupted` and resets cleanly to signed-out state instead of crashing the sidecar on startup (pinned in Task 1).
2. **Concurrent HTTP 401/429 responses during token expiry** -> `AuthManager.AccessToken` serializes refreshes (singleflight/mutex) and `PSNHTTPClient` honors `Retry-After` with exponential backoff without triggering duplicate OAuth bursts (pinned in Task 2).
3. **Sony rejects or changes the undocumented online-status write endpoint** -> `SocialClient.SetOnlineStatus` returns typed `ErrPresenceWriteUnsupported`, switching the UI header pill to read-only degraded mode instead of error loops (pinned in Task 3).
4. **Steam Deck sleep/resume drops ICE and WebSocket sockets mid-party** -> `VoiceEngine` detects clock-jump / missed heartbeat / failed ICE state, tears down stale PipeWire streams cleanly, and emits a `rejoin_available` event with the prior party ID (pinned in Task 4).
5. **Stale, timed-out, or wrong-nonce LAN QR login submission** -> `AuthWebServer` rejects with HTTP `403`/`410`, never overwrites an existing session, and shuts down its LAN listener immediately on success or 5-minute timeout (pinned in Task 5).

---

## File Structure

- **Root & Packaging:** `.gitignore`, `Makefile`, `plugin.json`, `package.json`, `tsconfig.json`, `rollup.config.js`, `main.py`, `README.md`, `scripts/package-release.sh`, `.github/workflows/release.yml`
- **Go Sidecar (`daemon/`):**
  - `daemon/go.mod` — Go module definition
  - `daemon/internal/vault/vault.go` — AES-256-GCM token vault (`0600` key + atomic persistence)
  - `daemon/internal/psn/auth.go` — `npsso` -> OAuth token exchange & serialized auto-refresh
  - `daemon/internal/psn/http.go` — Rate-limited PSN HTTP client with `Retry-After` / backoff
  - `daemon/internal/psn/types.go` — Shared PSN domain models (Friend, Party, Invite, Thread, Message, OnlineStatus)
  - `daemon/internal/psn/social.go` — Open parties, pending invites, friends online, create/join/leave party, set online status
  - `daemon/internal/psn/chat.go` — Group threads, paginated history, send message, attachment placeholder mapping
  - `daemon/internal/psn/events.go` — PSN WebSocket push listener with reconnect & polling fallback
  - `daemon/internal/voice/worker.go` — Decoupled `VoiceWorker` interface & state types
  - `daemon/internal/voice/sony_adapter.go` — Isolated Sony WebRTC SDP/role/Opus compatibility adapter
  - `daemon/internal/voice/engine.go` — `pion/webrtc` `VoiceWorker` implementation, VAD, per-user gain/mute, sleep/resume detector
  - `daemon/internal/audio/pipewire.go` — PipeWire device discovery (`echo-cancel-source` preference) & audio I/O bridge
  - `daemon/internal/audio/mixer.go` — Software noise gate, per-participant 0–200% gain, and PipeWire Game/Voice mix controller
  - `daemon/internal/authweb/server.go` — Ephemeral LAN QR companion auth HTTP server
  - `daemon/internal/ipc/server.go` — Authenticated `127.0.0.1` HTTP + WebSocket IPC server
  - `daemon/cmd/psn-spike/main.go` — Phase 0 standalone CLI to verify live PSN endpoints on a burner account
  - `daemon/cmd/ps5-chat-daemon/main.go` — Production sidecar entrypoint
- **Python Supervisor Tests (`tests/`):** `tests/test_main.py`
- **Decky Frontend (`src/`):**
  - `src/types.ts` — Frontend domain & IPC event types
  - `src/api/client.ts` — Typed wrapper over `@decky/api` `callable` & `addEventListener`
  - `src/state/usePsnStore.ts` — Central plugin state synced from sidecar events
  - `src/components/HeaderBar.tsx` — Online Status dropdown + Active Voice Pill
  - `src/components/AuthView.tsx` — ToS/burner warning, QR LAN login view, manual `npsso` paste fallback
  - `src/components/PartiesPane.tsx` — Open Parties, Pending Invites, Create Party (open/closed + friend picker)
  - `src/components/FriendsPane.tsx` — Online Friends list with game presence & quick actions
  - `src/components/ChatsPane.tsx` — Message threads, placeholder media rendering, Steam OSK composer, `R2` jump, group voice launch
  - `src/components/ActiveVoiceBanner.tsx` — Persistent compact voice bar across tabs
  - `src/components/ActivePartyPanel.tsx` — Speaking rings, per-user 0–200% sliders, mute, noise gate, Game/Voice mix, Rejoin prompt
  - `src/components/SettingsPane.tsx` — Audio device picker, mic AGC lock, sign out, diagnostics export
  - `src/index.tsx` — `definePlugin` entrypoint, two-pane QAM layout, `L1`/`R1`/`L2`/`R2` controller bindings

---

### Task 1: Repository Init, Go Sidecar Module & Encrypted Credential Vault

**Files:**
- Create: `.gitignore`
- Create: `Makefile`
- Create: `daemon/go.mod`
- Create: `daemon/internal/vault/vault.go`
- Test: `daemon/internal/vault/vault_test.go`

**Interfaces:**
- Consumes: none
- Produces:
  - `type Credentials struct { AccessToken, RefreshToken, NPSSO string; ExpiresAt time.Time }`
  - `var ErrVaultNotFound, ErrVaultCorrupted error`
  - `func New(dir string) (*Vault, error)`
  - `func (v *Vault) Save(creds Credentials) error`
  - `func (v *Vault) Load() (Credentials, error)`
  - `func (v *Vault) Purge() error`

- [ ] **Step 1: Initialize git repo, `.gitignore`, `Makefile`, and `daemon/go.mod`**
  Create `.gitignore` (ignoring `node_modules/`, `dist/`, `bin/`, `*.zip`, `.env`, `*.key`, `vault.enc`), `daemon/go.mod` (`module github.com/davidlockwood/ps5_chat/daemon`, `go 1.22`), and `Makefile` with targets `build-daemon`, `build-spike`, `test-go`, `test-py`, `test-ui`, `package`. Run `git init` in WSL.
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git init && ls -la daemon/go.mod Makefile .gitignore"`
  Expected: git repo initialized and all three files present.

- [ ] **Step 2: Write failing tests for encrypted vault round-trip, permissions, purge, and corruption recovery**
  In `daemon/internal/vault/vault_test.go`, write:
  - `TestVaultSaveLoadRoundTrip`: saves `Credentials`, reloads via a new `Vault` instance on the same temp dir, asserts equality, asserts key file and ciphertext file have `0600` permissions, and asserts plaintext token string does not appear anywhere in the ciphertext file.
  - `TestVaultPurgeRemovesFiles`: calls `Purge()`, asserts subsequent `Load()` returns `ErrVaultNotFound`.
  - `TestVaultCorruptedFileReturnsErrVaultCorrupted` *(Review Focus #1)*: truncates/flips bytes in the encrypted vault file, asserts `Load()` returns `ErrVaultCorrupted` without panicking.

- [ ] **Step 3: Run tests to verify they fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test ./internal/vault/..."`
  Expected: FAIL (package/symbols undefined).

- [ ] **Step 4: Implement `Vault` in `daemon/internal/vault/vault.go`**
  Use `crypto/aes`, `crypto/cipher` (GCM), `crypto/rand` for a 32-byte key stored in `<dir>/vault.key` (`0600`), atomic temp-file + `os.Rename` writes to `<dir>/vault.enc` (`0600`), returning `ErrVaultNotFound` when missing and `ErrVaultCorrupted` on decode/GCM auth failure.

- [ ] **Step 5: Run tests to verify they pass**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test -v -race ./internal/vault/..."`
  Expected: PASS (all 3 tests).

- [ ] **Step 6: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add .gitignore Makefile daemon/go.mod daemon/internal/vault/ docs/ && git commit -m 'feat: initialize repo and encrypted PSN credential vault'"`

---

### Task 2: PSN OAuth Client, Rate Limiter & Phase 0 CLI Verification Harness

**Files:**
- Create: `daemon/internal/psn/http.go`
- Create: `daemon/internal/psn/auth.go`
- Create: `daemon/cmd/psn-spike/main.go`
- Test: `daemon/internal/psn/http_test.go`
- Test: `daemon/internal/psn/auth_test.go`

**Interfaces:**
- Consumes: `vault.Vault`, `vault.Credentials` (Task 1)
- Produces:
  - `type HTTPClient struct { ... }` with `func NewHTTPClient(base *http.Client) *HTTPClient` and `func (c *HTTPClient) Do(ctx context.Context, req *http.Request) (*http.Response, error)`
  - `type AuthManager struct { ... }` with `func NewAuthManager(v *vault.Vault, httpClient *HTTPClient, authBaseURL string) *AuthManager`
  - `func (a *AuthManager) ExchangeNPSSO(ctx context.Context, npsso string) (vault.Credentials, error)`
  - `func (a *AuthManager) AccessToken(ctx context.Context) (string, error)`
  - `func (a *AuthManager) SignOut() error`

- [ ] **Step 1: Write failing tests for rate-limit backoff and serialized concurrent token refresh**
  - In `daemon/internal/psn/http_test.go`: `TestHTTPClientRespectsRetryAfterAndBackoff` uses `httptest.NewServer` returning `429` with `Retry-After: 0` then `200`, asserting retry succeeds and stops after max retries on persistent `503`.
  - In `daemon/internal/psn/auth_test.go`:
    - `TestExchangeNPSSOAndSaveToVault`: mocks Sony `authorize` + `token` endpoints, asserts `ExchangeNPSSO` persists tokens to `vault.Vault`.
    - `TestConcurrentAccessTokenSingleRefresh` *(Review Focus #2)*: seeds an expired `access_token` with valid `refresh_token`, spawns 10 goroutines calling `AccessToken(ctx)` simultaneously, asserts the mock token refresh endpoint is hit **exactly once** and all 10 callers receive the new token.

- [ ] **Step 2: Run tests to verify they fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test ./internal/psn/..."`
  Expected: FAIL.

- [ ] **Step 3: Implement `HTTPClient` (`daemon/internal/psn/http.go`) and `AuthManager` (`daemon/internal/psn/auth.go`)**
  Implement `HTTPClient.Do` with bounded exponential backoff on `429`/`5xx` and `Retry-After` parsing; implement `AuthManager` with `sync.Mutex` double-checked refresh window (refreshing when within 60s of expiry) and Sony PlayStation App OAuth authorize/token endpoints (`ca.account.sony.com/api/authz/v3/oauth/authorize` and `/token`) with token values redacted from errors/logs.

- [ ] **Step 4: Create Phase 0 verification CLI in `daemon/cmd/psn-spike/main.go`**
  Subcommands: `auth --npsso <token>`, `friends`, `parties`, `set-status --status <online|busy|offline>`, `threads`, `send --group <id> --text <msg>`, `voice-probe --party <id>`. Reads/saves encrypted vault in `~/.cache/ps5-chat-spike` so live burner-account endpoints can be verified before full UI wiring.

- [ ] **Step 5: Run tests and verify `psn-spike` compiles**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test -v -race ./internal/psn/... && go build ./cmd/psn-spike"`
  Expected: PASS and binary compiles cleanly.

- [ ] **Step 6: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add daemon/internal/psn/ daemon/cmd/psn-spike/ && git commit -m 'feat: add PSN OAuth manager, rate-limited HTTP client, and Phase 0 spike CLI'"`

---

### Task 3: PSN Social, Presence Write (Degraded Mode), Open Parties, Invites & Text Chat

**Files:**
- Create: `daemon/internal/psn/types.go`
- Create: `daemon/internal/psn/social.go`
- Create: `daemon/internal/psn/chat.go`
- Create: `daemon/internal/psn/events.go`
- Test: `daemon/internal/psn/social_test.go`
- Test: `daemon/internal/psn/chat_test.go`
- Test: `daemon/internal/psn/events_test.go`

**Interfaces:**
- Consumes: `psn.AuthManager`, `psn.HTTPClient` (Task 2)
- Produces:
  - `type OnlineStatus string` (`StatusOnline`, `StatusBusy`, `StatusOffline`)
  - `var ErrPresenceWriteUnsupported error`
  - `type Friend, PartySummary, PartyInvite, ChatThread, ChatMessage, PushEvent struct`
  - `SocialClient`: `ListOnlineFriends(ctx)`, `ListOpenParties(ctx)`, `ListPendingInvites(ctx)`, `CreateParty(ctx, name string, open bool, inviteAccountIDs []string)`, `JoinParty(ctx, partyID string)`, `LeaveParty(ctx, partyID string)`, `RespondInvite(ctx, inviteID string, accept bool)`, `SetOnlineStatus(ctx, status OnlineStatus) error`
  - `ChatClient`: `ListThreads(ctx)`, `GetMessages(ctx, groupID, cursor string, limit int)`, `SendMessage(ctx, groupID, body string)`, `StartGroupVoice(ctx, groupID string) (PartySummary, error)`
  - `EventStream`: `Subscribe(ctx) (<-chan PushEvent, error)`

- [ ] **Step 1: Write failing tests for social, presence write fallback, chat placeholders, and event reconnect**
  - `daemon/internal/psn/social_test.go`:
    - `TestListOnlineFriendsAndOpenParties`: mocks `m.np.playstation.com` responses, asserts friends are sorted (in-party -> in-game -> online) and open parties + pending invites decode properly.
    - `TestSetOnlineStatusDegradedMode` *(Review Focus #3)*: mocks HTTP `403`/`404`/`405` on the presence write endpoint, asserts `SetOnlineStatus` returns `ErrPresenceWriteUnsupported` rather than a generic retryable error.
  - `daemon/internal/psn/chat_test.go`:
    - `TestGetMessagesMapsMediaToPlaceholders`: mocks PS5 message payloads containing image, sticker, and voice-clip message types, asserts `ChatMessage.Body` renders `[Image]`, `[Sticker]`, and `[Voice message]` respectively while preserving plain text messages verbatim.
    - `TestSendMessageAndStartGroupVoice`: asserts POST payload format and group-linked voice session return.
  - `daemon/internal/psn/events_test.go`:
    - `TestEventStreamFallsBackToPollingOnSocketDrop`: drops mock WebSocket, asserts `EventStream` emits updates via fallback poll tick and reconnects with backoff.

- [ ] **Step 2: Run tests to verify they fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test ./internal/psn/..."`
  Expected: FAIL.

- [ ] **Step 3: Implement `types.go`, `social.go`, `chat.go`, and `events.go`**
  Keep all `m.np.playstation.com` endpoint paths in a single endpoint table at the top of `social.go`/`chat.go` so Phase 0 live-capture adjustments require editing one place.

- [ ] **Step 4: Run tests to verify they pass**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test -v -race ./internal/psn/..."`
  Expected: PASS.

- [ ] **Step 5: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add daemon/internal/psn/ && git commit -m 'feat: implement PSN social, presence, open parties, text chat, and event stream'"`

---

### Task 4: Decoupled Party Voice Worker (`pion/webrtc`), Sony Adapter & PipeWire Audio/Mixer Bridge

**Files:**
- Create: `daemon/internal/voice/worker.go`
- Create: `daemon/internal/voice/sony_adapter.go`
- Create: `daemon/internal/voice/engine.go`
- Create: `daemon/internal/audio/pipewire.go`
- Create: `daemon/internal/audio/mixer.go`
- Test: `daemon/internal/voice/sony_adapter_test.go`
- Test: `daemon/internal/voice/engine_test.go`
- Test: `daemon/internal/audio/mixer_test.go`

**Interfaces:**
- Consumes: `psn.AuthManager`, `psn.SocialClient` (Tasks 2–3)
- Produces:
  - `type VoiceWorker interface { Join(ctx, partyID string) error; Leave(ctx) error; SetSelfMute(muted bool); SetNoiseGate(db float64); SetParticipantVolume(accountID string, pct int); SetParticipantMute(accountID string, muted bool); SetAudioMix(balance float64) error; State() VoiceState; Events() <-chan VoiceEvent }`
  - `type AudioBridge interface { ListDevices(ctx) ([]AudioDevice, error); SetInputDevice(id string) error; SetOutputDevice(id string) error; SetGameVoiceMix(balance float64) error; SetMicAGCLock(locked bool) error }`

- [ ] **Step 1: Add `github.com/pion/webrtc/v4` to `daemon/go.mod` and write failing tests**
  - `daemon/internal/voice/sony_adapter_test.go`: `TestSonySDPAdapterAppliesOpusAndRoleOverrides` verifies deterministic SDP offer/answer munging (Opus 48kHz stereo/mono fmtp, DTLS setup role) without corrupting ICE credentials.
  - `daemon/internal/audio/mixer_test.go`:
    - `TestMixerPerUserGainAndNoiseGate`: feeds PCM int16 frames for 2 participants at 150% and 0% (muted), asserts clipped-safe mixing and noise-gate attenuation below threshold.
    - `TestPipeWireDeviceSelectionPrefersEchoCancelSource`: feeds mocked `wpctl`/`pactl` source list containing `echo-cancel-source` and raw mic, asserts default selection picks `echo-cancel-source`.
  - `daemon/internal/voice/engine_test.go`:
    - `TestVoiceEngineHandlesSuspendResumeClockJump` *(Review Focus #4)*: injects a mock clock jump (>15s) + ICE failed transition during an active mock session, asserts `VoiceEngine` closes audio streams cleanly and emits `VoiceEvent{Type: "rejoin_available", PartyID: "party-1"}`.

- [ ] **Step 2: Run tests to verify they fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test ./internal/voice/... ./internal/audio/..."`
  Expected: FAIL.

- [ ] **Step 3: Implement `worker.go`, `sony_adapter.go`, `engine.go`, `pipewire.go`, and `mixer.go`**
  - `pipewire.go` discovers PipeWire sinks/sources (preferring `echo-cancel-source` for Steam Deck built-in speaker+mic AEC) and adjusts Game vs `PS5 Party Chat` stream volumes via `wpctl`/`pactl` behind a mockable command runner.
  - `engine.go` implements `VoiceWorker` using `pion/webrtc/v4` + `sony_adapter.go`, computing per-participant VAD speaking booleans and monitoring wall-clock/heartbeat deltas for Steam Deck sleep/resume.

- [ ] **Step 4: Run tests to verify they pass**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test -v -race ./internal/voice/... ./internal/audio/..."`
  Expected: PASS.

- [ ] **Step 5: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add daemon/go.mod daemon/go.sum daemon/internal/voice/ daemon/internal/audio/ && git commit -m 'feat: add decoupled pion/webrtc voice worker, Sony adapter, and PipeWire mixer'"`

---

### Task 5: Ephemeral LAN QR Auth Server, Loopback IPC Server & Daemon Entrypoint

**Files:**
- Create: `daemon/internal/authweb/server.go`
- Create: `daemon/internal/ipc/server.go`
- Create: `daemon/cmd/ps5-chat-daemon/main.go`
- Test: `daemon/internal/authweb/server_test.go`
- Test: `daemon/internal/ipc/server_test.go`

**Interfaces:**
- Consumes: `vault.Vault`, `psn.AuthManager`, `psn.SocialClient`, `psn.ChatClient`, `psn.EventStream`, `voice.VoiceWorker`, `audio.AudioBridge` (Tasks 1–4)
- Produces:
  - Loopback HTTP+WS IPC on `127.0.0.1:<port>` (prints JSON startup banner `{"port":N}` to stdout) requiring `Authorization: Bearer <secret>` (from env `PS5_CHAT_IPC_SECRET`).
  - Endpoints: `GET /health`, `GET /state`, `POST /auth/qr/start`, `POST /auth/npsso`, `POST /auth/signout`, `PUT /presence`, `POST /parties`, `POST /parties/{id}/join`, `POST /parties/leave`, `POST /invites/{id}/respond`, `GET /chats/{id}/messages`, `POST /chats/{id}/messages`, `POST /chats/{id}/voice`, `POST /voice/controls`, `POST /audio/mix`, `GET /audio/devices`, `POST /audio/devices`, `GET /ws` (event stream).

- [ ] **Step 1: Write failing tests for LAN QR auth security and authenticated loopback IPC**
  - `daemon/internal/authweb/server_test.go`:
    - `TestQRAuthServerAcceptsValidNonceAndAutoShutsDown`: starts ephemeral server, submits valid `nonce` + `npsso`, asserts callback fires and listener closes immediately.
    - `TestQRAuthServerRejectsBadNonceAndTimeout` *(Review Focus #5)*: submits wrong nonce -> asserts `403`; waits past short test timeout -> asserts listener shuts down and rejects further requests.
  - `daemon/internal/ipc/server_test.go`:
    - `TestIPCRejectsMissingBearerToken`: calls `/state` without bearer header -> asserts `401`.
    - `TestIPCStateNeverLeaksPSNTokens`: calls `/state` with valid bearer token -> asserts `200` and response body does not contain `npsso`, `access_token`, or `refresh_token`.

- [ ] **Step 2: Run tests to verify they fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat/daemon && go test ./internal/authweb/... ./internal/ipc/..."`
  Expected: FAIL.

- [ ] **Step 3: Implement `authweb/server.go`, `ipc/server.go`, and `cmd/ps5-chat-daemon/main.go`**
  Bind IPC strictly to `127.0.0.1:0`, handle `SIGINT`/`SIGTERM` by leaving active voice cleanly and shutting down listeners, and support `make build-daemon` outputting `bin/ps5-chat-daemon`.

- [ ] **Step 4: Run all Go tests and build `bin/ps5-chat-daemon`**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && make test-go && make build-daemon && file bin/ps5-chat-daemon"`
  Expected: All Go tests PASS; `bin/ps5-chat-daemon` is `ELF 64-bit LSB executable, x86-64`.

- [ ] **Step 5: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add daemon/ && git commit -m 'feat: add ephemeral LAN QR auth server, loopback IPC, and daemon entrypoint'"`

---

### Task 6: Decky Loader Plugin Scaffold & Python Backend Supervisor (`main.py`)

**Files:**
- Create: `plugin.json`
- Create: `package.json`
- Create: `tsconfig.json`
- Create: `rollup.config.js`
- Create: `main.py`
- Test: `tests/test_main.py`

**Interfaces:**
- Consumes: `bin/ps5-chat-daemon` loopback HTTP+WS IPC contract (Task 5)
- Produces: Decky Python RPC methods callable from `@decky/api`: `get_state`, `start_qr_login`, `submit_npsso`, `sign_out`, `set_online_status`, `create_party`, `join_party`, `leave_party`, `respond_invite`, `get_messages`, `send_message`, `start_group_voice`, `set_voice_controls`, `set_audio_mix`, `list_audio_devices`, `set_audio_devices`, `export_diagnostics`; Decky emitted events: `ps5_chat_event`.

- [ ] **Step 1: Create Decky plugin manifest and frontend build config**
  Create `plugin.json` (`name: "PS5 Chat"`, `author`, `flags: []`), `package.json` (`@decky/ui`, `@decky/api`, `react`, `typescript`, `vitest`, `rollup`), `tsconfig.json`, and `rollup.config.js` targeting `dist/index.js`.

- [ ] **Step 2: Write failing Python unit tests in `tests/test_main.py`**
  Mock `decky` module and sidecar subprocess/HTTP server:
  - `test_main_spawns_sidecar_with_random_secret_and_unloads_cleanly`: asserts `_main()` passes `PS5_CHAT_IPC_SECRET` via env (not argv), parses `{"port": N}`, and `_unload()` terminates the process.
  - `test_rpc_proxies_bearer_header_and_forwards_ws_events`: asserts `set_online_status("busy")` sends bearer auth to loopback IPC and incoming WS event triggers `decky.emit("ps5_chat_event", payload)`.

- [ ] **Step 3: Run tests to verify they fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && python3 -m unittest tests/test_main.py"`
  Expected: FAIL (`main.py` missing).

- [ ] **Step 4: Implement `Plugin` in `main.py`**
  Implement async `_main`, `_unload`, sidecar health/restart watchdog, loopback `aiohttp` proxy methods, and WS event forwarder using `decky.DECKY_PLUGIN_SETTINGS_DIR` and `decky.DECKY_PLUGIN_DIR`.

- [ ] **Step 5: Run Python tests to verify they pass**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && python3 -m unittest -v tests/test_main.py"`
  Expected: PASS.

- [ ] **Step 6: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add plugin.json package.json tsconfig.json rollup.config.js main.py tests/ && git commit -m 'feat: add Decky plugin scaffold and Python sidecar supervisor'"`

---

### Task 7: SteamCord-Inspired Two-Pane Decky QAM Frontend (Auth, Status, Parties, Friends & Text Chat)

**Files:**
- Create: `src/types.ts`
- Create: `src/api/client.ts`
- Create: `src/state/usePsnStore.ts`
- Create: `src/components/HeaderBar.tsx`
- Create: `src/components/AuthView.tsx`
- Create: `src/components/PartiesPane.tsx`
- Create: `src/components/FriendsPane.tsx`
- Create: `src/components/ChatsPane.tsx`
- Create: `src/index.tsx`
- Test: `src/__tests__/store.test.ts`

**Interfaces:**
- Consumes: Python RPC methods & `ps5_chat_event` stream (Task 6)
- Produces: `usePsnStore()` hook & SteamCord-inspired two-pane QAM UI shell with `L1`/`R1` tab cycling (`Parties`, `Friends`, `Chats`, `Settings`) and `R2` jump-to-latest-message.

- [ ] **Step 1: Install frontend dependencies and write failing store tests**
  Install npm packages with `pnpm install`. In `src/__tests__/store.test.ts`, write Vitest tests:
  - `optimisticOnlineStatusRollbackOnDegradedError`: calls `setOnlineStatus("busy")`, mocks `ErrPresenceWriteUnsupported`, asserts status reverts and `presenceWriteDegraded` becomes `true`.
  - `mergesIncomingChatAndInviteEvents`: dispatches `ps5_chat_event` for a new message and a pending invite, asserts unread count increments and invite appears in `pendingInvites`.

- [ ] **Step 2: Run Vitest to verify tests fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && pnpm test"`
  Expected: FAIL.

- [ ] **Step 3: Implement `types.ts`, `api/client.ts`, `state/usePsnStore.ts`, and core QAM panes**
  - `AuthView.tsx`: ToS/burner-account warning banner on first run, QR code SVG + LAN URL display for phone login, and manual `npsso` paste fallback via `@decky/ui` `TextField`.
  - `HeaderBar.tsx`: Online Status selector (`Online` / `Busy` / `Appear Offline`) with read-only degraded badge if unsupported, plus slot for active voice pill.
  - `PartiesPane.tsx`: Open Parties list, Pending Invites accept/decline list, and Create Party flow (open or closed with friend multi-picker).
  - `FriendsPane.tsx`: Online friends sorted by activity with quick actions (Message, Invite, Join).
  - `ChatsPane.tsx`: Thread list, message history with placeholder media badges, Steam OSK `TextField` composer, `R2` jump-to-latest, and header **Start/Join Voice** button.
  - `src/index.tsx`: `definePlugin` with expandable two-pane QAM layout, `L1`/`R1` tab switching, and `toaster.toast` notifications.

- [ ] **Step 4: Run Vitest and build Decky bundle**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && pnpm test && pnpm run build"`
  Expected: Vitest PASS and `dist/index.js` builds cleanly.

- [ ] **Step 5: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add package.json pnpm-lock.yaml src/ && git commit -m 'feat: implement SteamCord-inspired two-pane QAM UI for auth, parties, friends, and chat'"`

---

### Task 8: Active Party Voice UI, `L2` Call Controls, Settings & GitHub ZIP Sideload Packaging

**Files:**
- Create: `src/components/ActiveVoiceBanner.tsx`
- Create: `src/components/ActivePartyPanel.tsx`
- Create: `src/components/SettingsPane.tsx`
- Modify: `src/index.tsx`
- Modify: `src/components/HeaderBar.tsx`
- Test: `src/__tests__/voiceControls.test.ts`
- Create: `scripts/package-release.sh`
- Create: `.github/workflows/release.yml`
- Create: `README.md`

**Interfaces:**
- Consumes: `usePsnStore`, `src/api/client.ts` (Task 7), `bin/ps5-chat-daemon` (Task 5), `main.py` (Task 6)
- Produces: Complete sideloadable `ps5-chat-vX.Y.Z-linux-x86_64.zip` Decky plugin archive.

- [ ] **Step 1: Write failing tests for voice controls, `L2` shortcut focus, and suspend/resume rejoin state**
  In `src/__tests__/voiceControls.test.ts`:
  - `clampsPerUserVolumeBetween0And200AndMixBetween0And1`: asserts volume slider bounds (0–200%) and Game/Voice mix balance (`0.0`–`1.0`).
  - `surfacesRejoinPromptOnSuspendResumeEvent`: dispatches `rejoin_available` event, asserts `rejoinPartyId` is populated and clears after invoking `rejoinParty()`.

- [ ] **Step 2: Run Vitest to verify tests fail**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && pnpm test"`
  Expected: FAIL.

- [ ] **Step 3: Implement `ActiveVoiceBanner.tsx`, `ActivePartyPanel.tsx`, `SettingsPane.tsx`, and wire `L2` call-control jump in `src/index.tsx`**
  - `ActiveVoiceBanner.tsx`: Persistent compact bar across all tabs showing live party name, active speaker indicator, quick Mute, and Leave.
  - `ActivePartyPanel.tsx`: Speaking indicators, per-user volume sliders (0–200%) + local mute, self mic mute, noise gate slider, Game/Voice mix slider, and one-button **Rejoin Party** banner after sleep/resume.
  - `SettingsPane.tsx`: PipeWire input/output device pickers (highlighting SteamOS `echo-cancel-source`), mic AGC lock toggle, default Game/Voice mix, diagnostics export, ToS notice, and Sign Out.

- [ ] **Step 4: Create `scripts/package-release.sh`, `.github/workflows/release.yml`, and `README.md`**
  - `scripts/package-release.sh` runs `make build-daemon`, `pnpm run build`, stages `ps5-chat/` with `plugin.json`, `package.json`, `main.py`, `dist/index.js`, and `bin/ps5-chat-daemon` (chmod `+x`), and creates `ps5-chat-linux-x86_64.zip` + `.sha256`.
  - `README.md` documents burner-account safety notice, Phase 0 spike usage, Steam Deck Developer Mode ZIP sideloading steps, and controller shortcuts (`L1`/`R1`/`L2`/`R2`).

- [ ] **Step 5: Run full verification suite (Go + Python + Vitest + Rollup + ZIP package)**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && make test-go && make test-py && pnpm test && bash scripts/package-release.sh && unzip -l ps5-chat-linux-x86_64.zip"`
  Expected: All test suites PASS and ZIP contains `ps5-chat/plugin.json`, `ps5-chat/main.py`, `ps5-chat/dist/index.js`, and `ps5-chat/bin/ps5-chat-daemon`.

- [ ] **Step 6: Commit**
  Run: `wsl -d Ubuntu -- bash -lc "cd ~/repos/ps5_chat && git add src/ scripts/ .github/ README.md && git commit -m 'feat: add active voice UI, settings pane, and GitHub ZIP sideload packaging'"`
