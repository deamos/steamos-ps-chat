import { addEventListener, callable, removeEventListener } from "@decky/api";
import type {
  AppState,
  AudioDevice,
  ChatMessage,
  OnlineStatus,
  PartySummary,
  PsnEvent,
  QRSessionInfo,
  VoiceState,
} from "../types";

export const api = {
  getState: callable<[], AppState>("get_state"),
  startQrLogin: callable<[], QRSessionInfo>("start_qr_login"),
  submitNpsso: callable<[npsso: string], { authenticated?: boolean; error?: string }>("submit_npsso"),
  signOut: callable<[], { authenticated: boolean }>("sign_out"),
  disconnectPsn: callable<[], { disconnected: boolean }>("disconnect_psn"),
  connectPsn: callable<[], { disconnected: boolean }>("connect_psn"),
  setOnlineStatus: callable<
    [status: OnlineStatus],
    { onlineStatus?: OnlineStatus; degraded?: boolean; error?: string }
  >("set_online_status"),
  createParty: callable<
    [name: string, openParty: boolean, inviteAccountIds: string[]],
    PartySummary
  >("create_party"),
  joinParty: callable<[partyId: string], PartySummary>("join_party"),
  inviteToParty: callable<
    [partyId: string, accountIds: string[]],
    { ok?: boolean; error?: string }
  >("invite_to_party"),
  leaveParty: callable<[], { ok: boolean }>("leave_party"),
  respondInvite: callable<
    [inviteId: string, accept: boolean, partyId: string],
    { ok: boolean }
  >("respond_invite"),
  getMessages: callable<
    [groupId: string, cursor: string],
    { messages: ChatMessage[]; nextCursor?: string }
  >("get_messages"),
  sendMessage: callable<[groupId: string, body: string], { ok: boolean }>("send_message"),
  createDm: callable<
    [accountId: string, onlineId?: string],
    { groupId?: string; error?: string }
  >("create_dm"),
  startGroupVoice: callable<[groupId: string], PartySummary>("start_group_voice"),
  setVoiceControls: callable<[controls: Record<string, unknown>], VoiceState>("set_voice_controls"),
  setAudioMix: callable<[balance: number], VoiceState>("set_audio_mix"),
  listAudioDevices: callable<[], { devices: AudioDevice[] }>("list_audio_devices"),
  setAudioDevices: callable<
    [
      inputId: string,
      outputId: string,
      micAgcLocked?: boolean,
      partySoundsEnabled?: boolean,
    ],
    { ok: boolean }
  >("set_audio_devices"),
  exportDiagnostics: callable<[], Record<string, unknown>>("export_diagnostics"),
  subscribeEvents: (cb: (ev: PsnEvent) => void): (() => void) => {
    const listener = addEventListener<[PsnEvent]>("ps_chat_event", cb);
    return () => {
      removeEventListener("ps_chat_event", listener);
    };
  },
};
