import type { AppState, OnlineStatus, PartyInvite, PsnEvent } from "../types";

export function createInitialState(): AppState {
  return {
    authenticated: false,
    disconnected: false,
    partySoundsEnabled: true,
    onlineStatus: "online",
    presenceWriteDegraded: false,
    friends: [],
    openParties: [],
    pendingInvites: [],
    threads: [],
    voice: {
      connected: false,
      selfMuted: false,
      noiseGateDb: -45,
      audioMixBalance: 0.5,
      participants: [],
    },
  };
}

export function normalizeAppState(raw: Partial<AppState> | null | undefined): AppState {
  const base = createInitialState();
  if (!raw || typeof raw !== "object") return base;
  const rawVoice = raw.voice && typeof raw.voice === "object" ? raw.voice : base.voice;
  return {
    authenticated: Boolean(raw.authenticated),
    disconnected: Boolean(raw.disconnected),
    partySoundsEnabled: raw.partySoundsEnabled !== false,
    settingsFilePath: raw.settingsFilePath,
    me: raw.me && typeof raw.me === "object" ? raw.me : undefined,
    activeParty:
      raw.activeParty && typeof raw.activeParty === "object"
        ? {
            ...raw.activeParty,
            members: Array.isArray(raw.activeParty.members) ? raw.activeParty.members : [],
          }
        : undefined,
    onlineStatus: raw.onlineStatus ?? base.onlineStatus,
    presenceWriteDegraded: Boolean(raw.presenceWriteDegraded),
    friends: Array.isArray(raw.friends) ? raw.friends : [],
    openParties: Array.isArray(raw.openParties)
      ? raw.openParties.map((p) => ({
          ...p,
          members: Array.isArray(p?.members) ? p.members : [],
        }))
      : [],
    pendingInvites: Array.isArray(raw.pendingInvites) ? raw.pendingInvites : [],
    threads: Array.isArray(raw.threads)
      ? raw.threads.map((t) => ({
          ...t,
          members: Array.isArray(t?.members) ? t.members : [],
        }))
      : [],
    threadsError: typeof raw.threadsError === "string" && raw.threadsError ? raw.threadsError : undefined,
    avatarCache:
      raw.avatarCache && typeof raw.avatarCache === "object" ? raw.avatarCache : undefined,
    voice: {
      ...base.voice,
      ...rawVoice,
      participants: Array.isArray(rawVoice.participants) ? rawVoice.participants : [],
    },
  };
}

export function clampParticipantVolume(pct: number): number {
  if (!Number.isFinite(pct)) return 100;
  return Math.max(0, Math.min(200, Math.round(pct)));
}

export function clampAudioMix(balance: number): number {
  if (!Number.isFinite(balance)) return 0.5;
  return Math.max(0, Math.min(1, balance));
}

export function applyStatusUpdateResult(
  state: AppState,
  previousStatus: OnlineStatus,
  res: { onlineStatus?: OnlineStatus; degraded?: boolean; error?: string }
): AppState {
  if (res.degraded || res.error) {
    return {
      ...state,
      onlineStatus: previousStatus,
      presenceWriteDegraded: Boolean(res.degraded) || state.presenceWriteDegraded,
    };
  }
  return {
    ...state,
    onlineStatus: res.onlineStatus ?? state.onlineStatus,
    presenceWriteDegraded: false,
  };
}

export function applyPsnEvent(state: AppState, ev: PsnEvent): AppState {
  switch (ev.type) {
    case "auth_changed":
      if (!ev.authenticated) {
        return createInitialState();
      }
      return {
        ...state,
        authenticated: true,
        disconnected: false,
      };
    case "connection_changed":
      return {
        ...state,
        disconnected: Boolean(ev.disconnected),
        ...(ev.disconnected
          ? {
              activeParty: undefined,
              voice: {
                ...state.voice,
                connected: false,
                partyId: undefined,
                participants: [],
              },
            }
          : {}),
      };
    case "presence_changed":
      return {
        ...state,
        onlineStatus: ev.onlineStatus ?? state.onlineStatus,
      };
    case "message":
      return {
        ...state,
        threads: state.threads.map((t) =>
          t.groupId === ev.groupId
            ? {
                ...t,
                unreadCount: t.unreadCount + 1,
                lastMessage: ev.summary ?? t.lastMessage,
              }
            : t
        ),
      };
    case "party_invite": {
      const invite = ev.payload as PartyInvite | undefined;
      if (!invite || !invite.invitationId) return state;
      const exists = state.pendingInvites.some((i) => i.invitationId === invite.invitationId);
      if (exists) return state;
      return {
        ...state,
        pendingInvites: [invite, ...state.pendingInvites],
      };
    }
    case "party_updated":
      if (!ev.activeParty) return state;
      return {
        ...state,
        activeParty: {
          ...ev.activeParty,
          members: Array.isArray(ev.activeParty.members) ? ev.activeParty.members : [],
        },
      };
    case "party_left":
      return {
        ...state,
        activeParty: undefined,
        voice: {
          ...state.voice,
          connected: false,
          partyId: undefined,
          selfSpeaking: false,
          selfMicLevel: 0,
          participants: [],
        },
      };
    case "rejoin_available":
      return {
        ...state,
        voice: {
          ...state.voice,
          ...(ev.voice ?? {}),
          connected: false,
          rejoinPartyId: ev.partyId ?? ev.voice?.rejoinPartyId,
          participants: Array.isArray(ev.voice?.participants) ? ev.voice.participants : [],
        },
      };
    case "voice_connected":
    case "voice_disconnected":
      return {
        ...state,
        voice: ev.voice
          ? {
              ...state.voice,
              ...ev.voice,
              participants: Array.isArray(ev.voice.participants) ? ev.voice.participants : [],
            }
          : state.voice,
      };
    default:
      return state;
  }
}
