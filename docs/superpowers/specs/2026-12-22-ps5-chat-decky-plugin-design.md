# PS5 Chat & Party Decky Plugin — Design Document

**Date:** 2026-12-22  
**Status:** Draft (Pending Review & Approval)  
**Target Platform:** SteamOS / Steam Deck (Linux `x86_64`, Decky Loader, PipeWire)

---

## 1. Intent & Why

PC and Steam Deck players who play cross-platform games with PlayStation 5 friends currently lack a native, controller-friendly way to use PlayStation Network (PSN) text chat and party voice chat inside Steam Gaming Mode. Existing workarounds force players to keep a phone next to them with the PlayStation App, route audio through clunky Bluetooth/virtual cables, or run heavy desktop/Android emulators.

This project builds a **SteamOS Decky Loader plugin** that brings **PS5 text chat, party voice chat, open party discovery, friends online presence, and online status switching** directly into Steam's Quick Access Menu (QAM):

- **Protocol & architecture inspiration:** `RinnetGroup/PartyBridge` (PSN OAuth, party sessions, WebRTC voice bridging, encrypted token storage).
- **UI & SteamOS UX inspiration:** `SteamCord` (expandable two-pane QAM layout, controller-first navigation, persistent active call controls, Game/Voice audio mix slider, native Steam on-screen keyboard).

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals (v1)
1. **Open Parties, Pending Invites & Friends Online:** Display all open/joinable PSN parties, pending closed-party invites (so missed toasts are never lost), and currently online PSN friends (with current game/activity presence).
2. **Online Status Selector:** Allow switching the user's own PSN status (`Online`, `Busy`, `Appear Offline`) directly from the plugin header.
3. **PS5 Text Chat & Group Voice:** Browse group chat threads, read message history (rendering non-text media like screenshots, stickers, and voice clips as descriptive placeholders such as `[Image]`, `[Sticker]`, `[Voice message]`), send text messages using Steam's native on-screen keyboard, receive live incoming messages, and start/join voice calls directly from a chat group.
4. **PS5 Party Voice Chat:** Create (open or closed/invite-only with a friend picker), join, and leave PSN voice parties; speak and listen via SteamOS PipeWire audio devices; see live speaking indicators; adjust per-user volume (0–200%) and local mute; toggle self mic mute (with noise gate + `L2` quick mute); adjust a **Game / Voice audio mix slider**.
5. **Background Call Persistence:** Voice calls stay connected and stable when the user closes the QAM to play a game, and recover cleanly across Steam UI reloads.
6. **Handheld-Friendly Login & Offline Sideloading:** Sign in to PSN without dropping to Desktop Mode, and distribute as a self-contained GitHub Release ZIP for Decky sideloading (bundling the Go sidecar binary directly in the archive).

### Non-Goals (v1)
- PS5 Share Screen video viewing or game screen streaming.
- Inline rendering/playback of PS5 chat media attachments (images, stickers, voice clips — placeholders only in v1; authenticated media proxy deferred to v2).
- Official Decky Plugin Store submission / `remote_binary` hosting (v1 targets GitHub Releases ZIP sideloading).
- Global in-game Push-to-Talk via raw `/dev/input` or Steam Input hooking (deferred to v2; v1 uses noise gate + QAM/`L2` mute toggle).
- Windows Big Picture or macOS support (SteamOS / Linux `x86_64` + PipeWire only for v1).
- Friend request management, trophy browsing, game invite launching, or soundboards.
- Automated headless username/password login (blocked by Sony CAPTCHA/anti-bot protections).

### Anti-Goals (Failure Modes to Avoid)
- **No WebRTC inside Steam's QAM CEF browser:** Game Mode CEF has unreliable `getUserMedia` mic permissions, suspends/unmounts QAM panels when closed, and cannot apply custom WebRTC packet/role patches expected by Sony's media servers.
- **No heavy Chromium/Electron sidecar:** Steam Deck shares 16 GB unified RAM between OS, Steam, and AAA games; a voice plugin should stay lightweight (~20–40 MB RSS, not 200+ MB).
- **No token leakage:** PSN `npsso`, OAuth access/refresh tokens must never be written to plaintext logs or exposed to the CEF frontend.
- **No silent ToS blindspots:** First-run UX must clearly warn users that unofficial PSN APIs carry account risk and recommend testing on a secondary/burner account.

---

## 3. Constraints & Technical Realities

1. **Unofficial PSN APIs:** Sony provides no public third-party API for PSN messaging, parties, presence writes, or voice chat. All PSN integration relies on reverse-engineered PlayStation App endpoints (`ca.account.sony.com`, `m.np.playstation.com`, and Sony's party/RTC signaling infrastructure).
2. **Mandatory Phase 0 Protocol Verification Spike & Fallback Gate:** Before building full UI or audio polish, we must verify on a burner PSN account:
   - Current OAuth token exchange (`npsso` → `access_token` / `refresh_token`).
   - Open party listing, pending party invites, group-linked closed-party voice sessions, friend presence listing, and group messaging endpoints.
   - **Online status write endpoint:** Public wrappers (`psnawp`, `psn-api`) only *read* presence; the exact PlayStation App `PUT`/`PATCH` endpoint for setting `Online` / `Busy` / `Appear Offline` must be confirmed/captured in Phase 0.
   - **Sony WebRTC signaling & SDP/role quirks:** Exact ICE/DTLS/SRTP/Opus parameters and packet/role behaviors required so Sony's SFU accepts and forwards audio without dropping the peer.
   - **Phase 0 Voice Fallback (our call):** Keep the voice engine strictly isolated behind a clean internal worker interface so that if Phase 0 proves Sony's SFU requires `libwebrtc`/Chromium-specific internals that `pion/webrtc` cannot cleanly reproduce, we can swap *only* the voice worker (e.g., to a `libwebrtc` C++ wrapper or a minimal headless Node helper) without reworking the Decky UI, `main.py`, or PSN social/chat modules.
3. **SteamOS Environment:**
   - Read-only root filesystem on SteamOS; all plugin files live inside Decky's plugin directory and writable state lives in `decky.DECKY_PLUGIN_SETTINGS_DIR` / `decky.DECKY_PLUGIN_RUNTIME_DIR`.
   - Audio is managed by **PipeWire + WirePlumber** (with `pipewire-pulse` compatibility layer).
   - Must handle Steam Deck **sleep/resume** cleanly (detect dropped sockets/stale ICE sessions and auto-reconnect or transition cleanly to disconnected state).
4. **Rate Limiting & Account Safety:** Conservative polling intervals (preferring WebSocket push events over polling), exponential backoff on HTTP `429`/`5xx`, and zero automated spam/bulk actions.

---

## 4. Approaches Considered

| Approach | Summary | Tradeoffs | Decision |
| :--- | :--- | :--- | :--- |
| **1. Decky UI + `main.py` + Native Sidecar (Go)** | React/TS QAM frontend + Python supervisor (`main.py`) managing a single compiled Linux `x86_64` Go binary (`pion/webrtc` + PipeWire) bundled directly in the GitHub release ZIP. | **Pros:** ~20–40 MB RAM footprint, single self-contained binary bundled in the ZIP (works offline), full low-level control over WebRTC SDP/ICE/RTP packets for Sony's quirks, native PipeWire audio & Game/Voice mixing.<br>**Cons:** Higher upfront effort porting Sony WebRTC signaling & quirks instead of reusing Chromium's WebRTC stack. | **Selected** |
| **2. Decky UI + `main.py` + Headless Electron/Node Helper** | Adapt PartyBridge's Electron/Node voice helper to run headlessly on Linux (similar to SteamCord + Vesktop). | **Pros:** Fastest path to reusing Chromium WebRTC + PartyBridge's existing patches.<br>**Cons:** ~150–250 MB RAM & ~150+ MB disk footprint on Steam Deck; still requires rewriting PartyBridge's Windows DPAPI, audio, and firewall code for Linux/PipeWire. | Rejected |
| **3. Pure Decky CEF WebRTC** | Run `RTCPeerConnection` + `getUserMedia` directly in Decky's QAM React frontend. | **Pros:** Zero native sidecar binary.<br>**Cons:** Unreliable mic permissions in Game Mode CEF, call drops on QAM unmount/reload, cannot patch WebRTC internals for Sony's SFU. | Rejected |

**Language call (our call, left open to adjustment if needed):** **Go** with `pion/webrtc` is selected for the native sidecar over Rust because `pion/webrtc` is pure Go, makes custom SDP/ICE/RTP/role interception straightforward without C++ WebRTC builds, cross-compiles cleanly to Linux `x86_64` for SteamOS, and keeps build/CI complexity low.

---

## 5. System Architecture

```text
+-----------------------------------------------------------------------+
| Steam Gaming Mode (CEF / Quick Access Menu)                           |
|  Decky Frontend (React + TypeScript + @decky/ui + @decky/api)         |
|  - Two-pane QAM UI (Parties, Friends, Chats, Active Party, Settings)  |
|  - Header Online Status selector + Persistent Active Voice Banner     |
|  - Controller bindings (L1/R1 tabs, L2 call controls, R2 latest msg)  |
+-----------------------------^-----------------------------------------+
                              | Decky RPC + Event Emitter (@decky/api)
+-----------------------------v-----------------------------------------+
| Decky Backend Supervisor (main.py - Python)                           |
|  - Spawns & health-checks native sidecar on _main()                   |
|  - Terminates sidecar & cleans up audio on _unload()                  |
|  - Generates per-session IPC bearer secret; proxies RPC/events        |
+-----------------------------^-----------------------------------------+
                              | Localhost HTTP + WebSocket (127.0.0.1:<port>)
+-----------------------------v-----------------------------------------+
| Native Sidecar Daemon (bin/ps5-chat-daemon - Go, Linux x86_64)        |
|  +-----------------------+  +--------------------------------------+  |
|  | PSN Auth & Vault      |  | Ephemeral LAN QR Auth Server         |  |
|  | - OAuth exchange      |  | (only active during login flow)      |  |
|  | - Auto token refresh  |  +--------------------------------------+  |
|  | - AES-GCM local store |                                            |
|  +-----------------------+  +--------------------------------------+  |
|  | PSN Social & Chat     |  | Party Signaling & Voice Engine       |  |
|  | - Open parties        |  | - Party session REST + WS signaling  |  |
|  | - Friends + presence  |  | - pion/webrtc (Opus + Sony quirks)   |  |
|  | - Set online status   |  | - Per-user gain, mute, VAD indicators|  |
|  | - Group text chat     |  +------------------^-------------------+  |
|  | - WS push listener    |                     |                      |
|  +-----------------------+  +------------------v-------------------+  |
|                             | PipeWire Audio & Mixer Bridge        |  |
|                             | - Mic capture + Party playback node  |  |
|                             | - Game / Voice balance slider control|  |
|                             +--------------------------------------+  |
+-----------------------------------------------------------------------+
```

---

## 6. Detailed Component Design

### 6.1 Authentication & Encrypted Credential Storage
- **Primary Flow — LAN Companion QR Login (Handheld-Friendly):**
  1. User selects **Sign In to PSN** in the plugin.
  2. The sidecar starts a short-lived local HTTP server on the Steam Deck's LAN IP (random port + one-time CSRF/session nonce) and returns a QR code + short URL to the QAM UI.
  3. User scans the QR code on their phone/PC on the same Wi-Fi, follows guided links to sign in at Sony's official login page and submit the `npsso` token (from `ca.account.sony.com/api/v1/ssocookie`) into the local Deck form.
  4. Sidecar exchanges `npsso` via Sony OAuth for `access_token` + `refresh_token`, verifies the session, immediately shuts down the temporary LAN HTTP server, and notifies the QAM UI.
- **Fallback Flow — Direct Paste:** Input field in Settings (using Steam OSK) to paste an `npsso` token directly if LAN companion access is unavailable.
- **Persistence & Security:**
  - Tokens are encrypted with AES-256-GCM using a locally generated key stored with `0600` permissions in `DECKY_PLUGIN_SETTINGS_DIR` (or OS keyring if available in Game Mode; file-based `0600` key in plugin settings dir is the reliable SteamOS default since KWallet is typically locked in Gaming Mode).
  - Automatic background refresh before `access_token` expiry.
  - **Sign Out** purges all saved credentials and disconnects active WebSockets/voice sessions.

### 6.2 Open Parties, Pending Invites, Friends Online & Online Status
- **Open Parties & Pending Invites:**
  - **Open Parties** section lists all currently joinable/open PSN parties the user can see (party name/title, host, member count, member avatars/names, join button).
  - **Pending Invites** section lists active closed/invite-only party invites so missed toast notifications can still be accepted or declined cleanly.
  - Supports **Create Party** (open, or closed/invite-only with a friend multi-picker) and **Join Party** / **Leave Party**.
- **Friends Online List:**
  - Displays online friends sorted by status (in-party / in-game / online), showing PSN Online ID, avatar, online state, and active title/game presence.
  - Quick actions on a friend: **Message**, **Invite to Party** (when in a party), or **Join Party** (if they are in an open party).
- **Online Status Selector:**
  - Always accessible in the top plugin header: `Online` (green), `Busy` (orange/red), `Appear Offline` (gray).
  - Calls the verified PSN presence write endpoint and updates local state optimistically with rollback + toast notification on failure.
  - *Degraded-mode safeguard:* If Sony alters or restricts the write endpoint, the status pill clearly displays read-only status with a concise error indicator rather than silently failing.

### 6.3 PS5 Text Chat & Group Voice Integration
- Lists all PSN message groups/threads (including active party chat threads), ordered by most recent activity, with unread indicators.
- Selecting a thread loads recent message history with lazy scroll-up pagination, and provides a header action to **Start / Join Voice Call** directly for that group (matching PS5's group-backed closed party model).
- Non-text attachments (screenshots, stickers, voice clips) render as clean descriptive placeholders (`[Image]`, `[Sticker]`, `[Voice message]`) in v1.
- Incoming messages stream in real time via PSN's push/WebSocket event channel (with safe fallback polling if the push socket reconnects).
- Text input triggers Steam's native on-screen keyboard (`TextField` via `@decky/ui`), supports quick send, and `R2` jumps to the latest message.

### 6.4 Party Voice Engine & PipeWire Audio Pipeline
- **WebRTC Engine (`pion/webrtc` behind a decoupled worker interface):**
  - Handles party session signaling (join/leave, member list, SDP offer/answer, ICE candidates, STUN/TURN relay fallback).
  - Isolates Sony-specific WebRTC compatibility behaviors (SDP munging, codec/Opus parameters, DTLS/role behavior, keepalive/heartbeat frames) in a dedicated `sonywebrtc` adapter package so future Sony protocol updates—or a Phase 0 voice-worker swap—stay localized.
- **PipeWire Audio I/O & Echo Cancellation (our call):**
  - Captures microphone audio from the selected PipeWire source—explicitly preferring SteamOS's built-in PipeWire echo-cancelled source (`echo-cancel-source` / default SteamOS input) so built-in Steam Deck speakers + mic work without bundling C++ `webrtc-audio-processing` in v1—and outputs mixed party audio to the selected PipeWire sink, labeled clearly as `PS5 Party Chat` in PipeWire.
  - **Per-user controls:** Individual participant volume (0%–200%), local mute toggle, and real-time voice activity detection (VAD) speaking rings.
  - **Self controls (our call):** Mic mute toggle (`L2` shortcut + QAM button), software noise gate, and mic gain/override lock (preventing aggressive AGC from fighting Steam's mic slider, inspired by SteamCord). Global in-game Push-to-Talk via raw `/dev/input` is deferred to v2.
  - **Game / Voice Audio Mix Slider:** Adjusts the relative volume between the `PS5 Party Chat` PipeWire stream and active game audio streams in PipeWire (mirroring SteamCord and PS5 Control Center).
- **Resilience:**
  - Runs completely independently of the QAM UI; closing/reopening QAM re-syncs current party state immediately over local WebSocket.
  - Detects Steam Deck suspend/resume (clock jump / dead ICE state) and cleanly reconnects or surfaces a one-button **Rejoin Party** prompt.

### 6.5 SteamCord-Inspired QAM UI & Controller UX
- **Two-Pane Expandable QAM Layout:**
  - Expands cleanly within Decky's QAM (matching Steam's native Friends/SteamCord width behavior) with a left navigation/list pane and a right detail/chat/voice pane.
- **Header Bar:**
  - Left: Current PSN user avatar + **Online Status selector** (`Online` / `Busy` / `Appear Offline`).
  - Right: Compact **Active Voice Pill** (party member count + quick mute indicator) when in a voice party.
- **Tabs (`L1` / `R1`):**
  1. **Parties:** Open parties list, **+ Create Party** button, and active party management.
  2. **Friends:** Online friends list with game presence and quick actions.
  3. **Chats:** Message threads list + conversation view with Steam OSK composer.
  4. **Settings:** Account sign-in/out, audio input/output device picker, mic AGC lock, Game/Voice mix default, diagnostics/log export, and ToS/burner-account notice.
- **Controller Shortcuts:**
  - `L1` / `R1`: Switch main tabs.
  - `L2`: Jump focus straight to active Voice Call controls (Mute, Leave, Game/Voice slider).
  - `R2`: Jump to latest message in active chat thread.
- **Notifications:** Uses Decky/Steam native toast notifications (`toaster.toast`) for incoming party invites, new text messages (configurable), and voice connection status changes.

---

## 7. Phased Delivery Strategy

1. **Phase 0 — PSN Protocol Verification Spike (Gate before full build):**
   - Standalone Go CLI spike tested on a burner PSN account verifying: `npsso` OAuth exchange & refresh, open parties query, online friends query, **online status write endpoint**, text chat read/send, and **WebRTC voice join + bidirectional Opus audio** with a real PS5/PS App party.
2. **Phase 1 — Decky Plugin Scaffold & Sidecar IPC:**
   - Standard Decky plugin skeleton (`plugin.json`, `package.json`, `rollup.config.js`, `main.py`), Go sidecar build pipeline (`Makefile`), authenticated loopback HTTP/WS IPC, and LAN QR + paste auth flow with encrypted token storage.
3. **Phase 2 — Social, Presence & Text Chat (SteamCord Two-Pane UI):**
   - Expandable two-pane QAM UI with `L1`/`R1` tabs, Online Status header selector, Open Parties list, Online Friends list, and real-time PS5 Text Chat with Steam OSK.
4. **Phase 3 — Party Voice Chat & PipeWire Audio Engine:**
   - Full `pion/webrtc` party voice integration, PipeWire mic/speaker routing, per-user volume/mute, speaking indicators, persistent Active Voice Banner, `L2` shortcut, and Game/Voice audio mix slider.
5. **Phase 4 — Hardening, Sleep/Resume & GitHub Release Packaging:**
   - Suspend/resume recovery, network drop handling, rate-limit hardening, audio device hot-swap (Bluetooth/USB headsets), and automated GitHub Releases ZIP packaging bundling the Decky plugin + compiled Linux `x86_64` `bin/ps5-chat-daemon` binary for offline Decky sideloading.

---

## 8. What's Left to the Builder

- Exact Go PipeWire/PulseAudio audio binding library (e.g., `malgo`/miniaudio or `libpulse` via PipeWire's PulseAudio layer for audio I/O, plus `wpctl`/`pactl` or native PipeWire graph calls for Game/Voice stream mixing), chosen after verifying what links cleanly with minimal cgo/runtime dependencies on SteamOS.
- Exact CSS/inline styling tokens to match the current SteamOS Gamepad UI theme.
- Exact internal Go package layout, Decky TypeScript state management (React Context vs lightweight store), and unit/integration test harness structure.
- Exact `Makefile` / GitHub Actions cross-compilation setup for producing the Linux `x86_64` sidecar binary.
