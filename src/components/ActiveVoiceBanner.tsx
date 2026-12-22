import { Focusable } from "@decky/ui";
import React from "react";
import { api } from "../api/client";
import type { VoiceState } from "../types";
import { FocusItem } from "./FocusItem";

interface ActiveVoiceBannerProps {
  voice: VoiceState;
  onRejoin: () => void;
  onRefresh: () => void;
}

export const ActiveVoiceBanner: React.FC<ActiveVoiceBannerProps> = ({
  voice,
  onRejoin,
  onRefresh,
}) => {
  if (!voice.connected && voice.rejoinPartyId) {
    return (
      <Focusable
        flow-children="horizontal"
        style={{
          padding: "6px 8px",
          background: "rgba(245,166,35,0.16)",
          borderBottom: "1px solid #f5a623",
          display: "flex",
          justifyContent: "space-between",
          alignItems: "center",
          gap: "6px",
          width: "100%",
          boxSizing: "border-box",
        }}
      >
        <span style={{ fontSize: "11px", minWidth: 0, flex: 1 }}>Disconnected after sleep</span>
        <FocusItem
          onActivate={onRejoin}
          style={{
            background: "#0070d1",
            color: "#fff",
            borderRadius: "6px",
            padding: "4px 8px",
            fontSize: "10px",
            fontWeight: 600,
            flexShrink: 0,
            cursor: "pointer",
          }}
        >
          Rejoin
        </FocusItem>
      </Focusable>
    );
  }

  if (!voice.connected) return null;

  return (
    <Focusable
      flow-children="horizontal"
      style={{
        padding: "6px 8px",
        background: "rgba(31,111,67,0.22)",
        borderBottom: "1px solid rgba(31,111,67,0.6)",
        display: "flex",
        justifyContent: "space-between",
        alignItems: "center",
        gap: "6px",
        width: "100%",
        boxSizing: "border-box",
      }}
    >
      <div
        style={{
          display: "flex",
          alignItems: "center",
          gap: "6px",
          minWidth: 0,
          flex: 1,
          fontSize: "11px",
        }}
      >
        <span
          style={{
            width: "8px",
            height: "8px",
            borderRadius: "50%",
            background: voice.selfMuted ? "#f85149" : voice.selfSpeaking ? "#3fb950" : "#8b949e",
            flexShrink: 0,
          }}
        />
        <span style={{ fontWeight: 600, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
          {voice.selfMuted ? "Voice (Muted)" : voice.selfSpeaking ? "Talking..." : "In Voice"}
        </span>
      </div>
      <div style={{ display: "flex", gap: "4px", flexShrink: 0 }}>
        <FocusItem
          onActivate={async () => {
            await api.setVoiceControls({ selfMuted: !voice.selfMuted });
            onRefresh();
          }}
          style={{
            background: voice.selfMuted ? "#8b2c2c" : "rgba(255,255,255,0.14)",
            color: "#fff",
            borderRadius: "6px",
            padding: "4px 8px",
            fontSize: "10px",
            fontWeight: 600,
            cursor: "pointer",
          }}
          focusedStyle={{ background: "#0070d1" }}
        >
          {voice.selfMuted ? "Unmute" : "Mute"}
        </FocusItem>
        <FocusItem
          onActivate={async () => {
            await api.leaveParty();
            onRefresh();
          }}
          style={{
            background: "rgba(248,81,73,0.28)",
            color: "#fff",
            borderRadius: "6px",
            padding: "4px 8px",
            fontSize: "10px",
            fontWeight: 600,
            cursor: "pointer",
          }}
          focusedStyle={{ background: "#da3633" }}
        >
          Leave
        </FocusItem>
      </div>
    </Focusable>
  );
};
