# PS Chat — SteamOS Decky Loader Plugin

A lightweight SteamOS Decky Loader plugin for **PlayStation text chat, party voice chat, open parties, pending invites, online friends, and online status**, inspired by [PartyBridge](https://github.com/RinnetGroup/PartyBridge) and [SteamCord](https://github.com/Necrosiak/Steamcord).

> **Account Safety Notice:** Sony does not provide an official third-party PSN API. This plugin uses unofficial, reverse-engineered PlayStation App endpoints. Always test with a **secondary/burner PSN account** first.

## Features

### Sign-In & Connection
- **Phone QR Code Login:** Scan a local LAN QR code from your phone to authenticate without typing tokens on the Steam Deck.
- **Manual NPSSO & `settings.json` Login:** Paste an NPSSO token directly in the QAM UI or load it from `settings.json`.
- **Encrypted Token Storage:** Stores PSN tokens encrypted at rest using AES-256-GCM in the daemon.
- **Disconnect / Reconnect:** Pause your PSN connection while keeping your saved login, or sign out to purge local PSN tokens.0

### Parties & Voice Chat
- **Active Party View:** Displays party name, member list with avatars, speaking indicators, mute state, and live audio connection status (`Audio Connected` / `Audio Idle`).
- **One-Click Audio Connect & Sleep Recovery:** Connect audio from an active party, and rejoin quickly via the persistent voice banner after Steam Deck sleep/resume.
- **Mic Controls & Level Meter:** Toggle mic mute and monitor a live microphone input level bar with active talking indicator.
- **Game / Voice Audio Mix:** Real-time slider to balance game audio and party voice chat (from `100%` Game to `100%` Voice, with a `50/50` balanced midpoint).
- **Persistent Active Voice Banner:** Quick mute/unmute, speaking status, and leave controls visible across tabs while in voice.
- **Open Parties & Refresh:** Browse and join friends' open PlayStation parties with a manual refresh button.
- **Pending Party Invites:** Accept or decline incoming party invitations right from the Parties tab.
- **Start a Party:** Create and join an open or invite-only party with an optional custom name, and invite friends into your active party.
- **Party Join/Leave Sounds:** Optional audio chimes when you or another member joins or leaves a party.

### Friends
- **Online Friends List:** View friends' avatars, online/busy status, current game title, and whether they are in a party.
- **Quick Actions:** Send a direct message (`Msg` — opens an existing DM or creates one), invite a friend to your active party (`Invite`), or join a friend's open party (`Join`).

### Text Chat
- **Group & DM Threads:** Browse chat threads with member names, avatars, unread counts, and last-message previews.
- **Message History & Pagination:** Read chat history with a `Load Older` button to fetch earlier messages.
- **Send Messages:** Compose and send text messages directly from the QAM.
- **Start Group Voice:** Launch party voice chat directly from any chat thread via the `Voice` button.

### Audio & Settings
- **PipeWire Device Selection:** Choose input and output devices or follow SteamOS audio settings, with echo-cancel input labeling.
- **Lock Mic Gain to SteamOS Slider:** Toggle to prevent WebRTC automatic gain control (AGC) from overriding your handheld microphone volume.
- **Party Join/Leave Sounds Toggle:** Enable or disable party chime sound effects.
- **Diagnostics:** One-click status summary showing daemon, authentication, presence, and voice connection state.
- **Account Management:** Disconnect (keep login) or sign out and purge local PSN tokens.

### Controller-Friendly UI
- **Two-Pane QAM Layout:** Designed for gamepad focus navigation with a header bar showing your PSN avatar, Online ID, online status, and live voice badge.
- **Controller Shortcuts:**
  - **`L1` / `R1`**: Switch tabs (`Parties`, `Friends`, `Chats`, `Settings`)
  - **`L2`**: Jump to active party voice controls
  - **`R2`**: Jump to the latest message in the active chat thread

## Architecture

- **Frontend (`src/`):** React + TypeScript (`@decky/ui`, `@decky/api`) QAM interface with QR code generation.
- **Supervisor (`main.py`):** Decky Python plugin backend that spawns and proxies an authenticated `127.0.0.1` loopback connection and WebSocket event stream to the sidecar.
- **Native Sidecar (`daemon/` -> `bin/ps-chat-daemon`):** Lightweight Go (`pion/webrtc/v4` + PipeWire) daemon handling encrypted AES-256-GCM token storage, PSN OAuth/REST/WebSocket events, decoupled `VoiceWorker`, PipeWire echo-cancel source preference, party chimes, and Game/Voice audio mixing.

## Building & Sideloading on Steam Deck

```bash
pnpm install
bash scripts/package-release.sh
```

Copy `ps-chat.zip` to your Steam Deck and install via **Decky Loader -> Developer -> Install Plugin from ZIP**.
