import { toaster } from "@decky/api";
import { useCallback, useEffect, useState } from "react";
import { api } from "../api/client";
import type { AppState, OnlineStatus } from "../types";
import {
  applyPsnEvent,
  applyStatusUpdateResult,
  clampAudioMix,
  clampParticipantVolume,
  createInitialState,
  normalizeAppState,
} from "./psnReducer";

let cachedState: AppState | null = null;

export function usePsnStore() {
  const [state, setState] = useState<AppState>(() => cachedState ?? createInitialState());
  const [loading, setLoading] = useState(() => cachedState === null);

  const updateState = useCallback((updater: AppState | ((prev: AppState) => AppState)) => {
    setState((prev) => {
      const next = typeof updater === "function" ? updater(prev) : updater;
      cachedState = next;
      return next;
    });
  }, []);

  const refresh = useCallback(async () => {
    try {
      const next = await api.getState();
      if (next && typeof next.authenticated === "boolean") {
        updateState(normalizeAppState(next));
      }
    } finally {
      setLoading(false);
    }
  }, [updateState]);

  useEffect(() => {
    if (cachedState === null) {
      void refresh();
    }
    const unsub = api.subscribeEvents((ev) => {
      updateState((prev) => applyPsnEvent(prev, ev));
      if (ev.type === "auth_changed" && ev.authenticated) {
        void refresh();
      } else if (ev.type === "party_updated" && ev.summary) {
        toaster.toast({ title: "PS5 Party", body: ev.summary });
      } else if (ev.type === "party_invite") {
        toaster.toast({ title: "PS5 Party Invite", body: ev.summary ?? "New party invitation received" });
      } else if (ev.type === "rejoin_available") {
        toaster.toast({ title: "PS5 Party Disconnected", body: "Sleep/resume detected. Open PS5 Chat to rejoin." });
      }
    });
    return () => {
      unsub();
    };
  }, [refresh, updateState]);

  const setOnlineStatus = useCallback(
    async (status: OnlineStatus) => {
      const prevStatus = state.onlineStatus;
      updateState((s) => ({ ...s, onlineStatus: status }));
      const res = await api.setOnlineStatus(status);
      updateState((s) => applyStatusUpdateResult(s, prevStatus, res));
      if (res.degraded) {
        toaster.toast({
          title: "Online Status Read-Only",
          body: "Sony rejected the status write endpoint; showing current status only.",
        });
      }
    },
    [state.onlineStatus, updateState]
  );

  const setParticipantVolume = useCallback(async (participantId: string, pct: number) => {
    const clamped = clampParticipantVolume(pct);
    const voice = await api.setVoiceControls({ participantId, participantVolumePct: clamped });
    if (voice && Array.isArray(voice.participants)) {
      updateState((s) => ({ ...s, voice }));
    }
  }, [updateState]);

  const setAudioMix = useCallback(async (balance: number) => {
    const clamped = clampAudioMix(balance);
    const voice = await api.setAudioMix(clamped);
    if (voice && Array.isArray(voice.participants)) {
      updateState((s) => ({ ...s, voice }));
    }
  }, [updateState]);

  const rejoinParty = useCallback(async () => {
    const target = state.voice.rejoinPartyId;
    if (!target) return;
    await api.joinParty(target);
    await refresh();
  }, [state.voice.rejoinPartyId, refresh]);

  return {
    state,
    loading,
    refresh,
    setOnlineStatus,
    setParticipantVolume,
    setAudioMix,
    rejoinParty,
  };
}
