import { toaster } from "@decky/api";
import { useCallback, useEffect, useRef, useState } from "react";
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
  const [synced, setSynced] = useState(() => cachedState !== null);
  const syncedRef = useRef(synced);
  syncedRef.current = synced;
  const inFlightRef = useRef(false);

  const updateState = useCallback((updater: AppState | ((prev: AppState) => AppState)) => {
    setState((prev) => {
      const next = typeof updater === "function" ? updater(prev) : updater;
      cachedState = next;
      return next;
    });
  }, []);

  const refresh = useCallback(async () => {
    if (inFlightRef.current) return;
    inFlightRef.current = true;
    try {
      const next = await api.getState();
      if (next && typeof next.authenticated === "boolean") {
        updateState(normalizeAppState(next));
        setSynced(true);
      }
    } catch {
      // Transient IPC errors during daemon startup/update should not force sign-out.
    } finally {
      inFlightRef.current = false;
      setLoading(false);
    }
  }, [updateState]);

  useEffect(() => {
    void refresh();
    const unsub = api.subscribeEvents((ev) => {
      updateState((prev) => applyPsnEvent(prev, ev));
      if (ev.type === "auth_changed" && ev.authenticated) {
        void refresh();
      } else if (ev.type === "connection_changed" && !ev.disconnected) {
        void refresh();
      } else if (ev.type === "message") {
        toaster.toast({
          title: ev.sender ? `PS Chat • ${ev.sender}` : "New PS Message",
          body: ev.summary ?? "New message received",
        });
      } else if (ev.type === "party_updated" && ev.summary) {
        toaster.toast({ title: "PS Party", body: ev.summary });
      } else if (ev.type === "party_invite") {
        toaster.toast({ title: "PS Party Invite", body: ev.summary ?? "New party invitation received" });
      } else if (ev.type === "rejoin_available") {
        toaster.toast({ title: "PS Party Disconnected", body: "Sleep/resume detected. Open PS Chat to rejoin." });
      }
    });
    return () => {
      unsub();
    };
  }, [refresh, updateState]);

  useEffect(() => {
    if (synced) return;
    const retry = setInterval(() => {
      if (!syncedRef.current) {
        void refresh();
      }
    }, 2_000);
    return () => {
      clearInterval(retry);
    };
  }, [synced, refresh]);

  useEffect(() => {
    if (!state.authenticated || state.disconnected) return;
    const timer = setInterval(() => {
      void refresh();
    }, 20_000);
    return () => {
      clearInterval(timer);
    };
  }, [state.authenticated, state.disconnected, refresh]);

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

  const leaveParty = useCallback(async () => {
    // Optimistically clear active party & voice state immediately for instant UI response.
    updateState((prev) => applyPsnEvent(prev, { type: "party_left" }));
    await api.leaveParty();
    void refresh();
  }, [updateState, refresh]);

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
    leaveParty,
    rejoinParty,
  };
}
