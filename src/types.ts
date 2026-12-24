export type OnlineStatus = "online" | "busy" | "offline";

export type MainTab = "parties" | "friends" | "chats" | "settings";

export interface SelfProfile {
  accountId: string;
  onlineId: string;
  displayName?: string;
  avatarUrl?: string;
  onlineStatus: OnlineStatus;
}

export interface Friend {
  accountId: string;
  onlineId: string;
  avatarUrl?: string;
  onlineStatus: OnlineStatus;
  gameTitle?: string;
  inParty: boolean;
  partyId?: string;
}

export interface PartyMember {
  accountId: string;
  onlineId: string;
  avatarUrl?: string;
  isHost: boolean;
  muted: boolean;
  speaking: boolean;
}

export interface PartySummary {
  partySessionId: string;
  partyName: string;
  joinable: boolean;
  maxMembers: number;
  members: PartyMember[];
  groupId?: string;
}

export interface PartyInvite {
  invitationId: string;
  partySessionId: string;
  partyName: string;
  fromOnlineId: string;
}

export interface ChatThread {
  groupId: string;
  groupName: string;
  members: string[];
  lastMessage?: string;
  lastModified?: string;
  unreadCount: number;
  hasVoice: boolean;
}

export interface ChatMessage {
  messageUid: string;
  senderAccountId?: string;
  senderOnlineId: string;
  messageType: number;
  body: string;
  createdTimestamp: string;
}

export interface ParticipantVoiceState {
  accountId: string;
  onlineId: string;
  volumePct: number;
  muted: boolean;
  speaking: boolean;
}

export interface VoiceState {
  connected: boolean;
  partyId?: string;
  selfMuted: boolean;
  selfSpeaking?: boolean;
  selfMicLevel?: number;
  noiseGateDb: number;
  audioMixBalance: number;
  rejoinPartyId?: string;
  lastError?: string;
  debugStatus?: string;
  participants: ParticipantVoiceState[];
}

export interface AudioDevice {
  id: string;
  name: string;
  kind: "input" | "output";
  echoCancel: boolean;
  isDefault: boolean;
}

export interface QRSessionInfo {
  url: string;
  nonce: string;
  expiresAt: string;
}

export interface AppState {
  authenticated: boolean;
  disconnected?: boolean;
  partySoundsEnabled?: boolean;
  settingsFilePath?: string;
  me?: SelfProfile;
  activeParty?: PartySummary;
  onlineStatus: OnlineStatus;
  presenceWriteDegraded: boolean;
  friends: Friend[];
  openParties: PartySummary[];
  pendingInvites: PartyInvite[];
  threads: ChatThread[];
  threadsError?: string;
  avatarCache?: Record<string, string>;
  voice: VoiceState;
}

export interface PsnEvent {
  type: string;
  groupId?: string;
  partyId?: string;
  sender?: string;
  summary?: string;
  authenticated?: boolean;
  disconnected?: boolean;
  onlineStatus?: OnlineStatus;
  activeParty?: PartySummary;
  voice?: VoiceState;
  payload?: unknown;
}
