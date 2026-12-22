# PS5 Chat — SteamOS Decky Loader Plugin

A lightweight SteamOS Decky Loader plugin for **PS5 text chat, party voice chat, open parties, pending invites, online friends, and online status switching**, inspired by [PartyBridge](https://github.com/RinnetGroup/PartyBridge) and [SteamCord](https://github.com/Necrosiak/Steamcord).

> **Account Safety Notice:** Sony does not provide an official third-party PSN API. This plugin uses unofficial, reverse-engineered PlayStation App endpoints. Always test with a **secondary/burner PSN account** first.

## Architecture

- **Frontend (`src/`):** React + TypeScript (`@decky/ui`, `@decky/api`) SteamCord-inspired two-pane QAM UI.
- **Supervisor (`main.py`):** Decky Python plugin backend that spawns and proxies an authenticated `127.0.0.1` loopback connection to the sidecar.
- **Native Sidecar (`daemon/` -> `bin/ps5-chat-daemon`):** Lightweight Go (`pion/webrtc/v4` + PipeWire) daemon handling encrypted AES-256-GCM token storage, PSN OAuth/REST/WebSocket events, decoupled `VoiceWorker`, PipeWire echo-cancel source preference, and Game/Voice audio mixing.

## Controller Shortcuts

- **`L1` / `R1`**: Switch tabs (`Parties`, `Friends`, `Chats`, `Settings`)
- **`L2`**: Jump to Active Party Voice controls (mute, per-user volume, Game/Voice mix)
- **`R2`**: Jump to latest message in active chat thread

## Phase 0 Live Verification Spike

Before testing live PSN endpoints inside Decky, run the standalone CLI against a **burner PSN account**:

```bash
make build-spike
./bin/psn-spike auth --npsso "<64-char-npsso>"
./bin/psn-spike token
```

## Building & Sideloading on Steam Deck

```bash
make test-go
make test-py
pnpm install && pnpm test && pnpm run typecheck
bash scripts/package-release.sh
```

Copy `ps5-chat-linux-x86_64.zip` to your Steam Deck and install via **Decky Loader -> Developer -> Install Plugin from ZIP**.
