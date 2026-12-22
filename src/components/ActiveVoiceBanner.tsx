import { ButtonItem, Focusable } from "@decky/ui";
import React from "react";
import { api } from "../api/client";
import type { VoiceState } from "../types";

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
        style={{
          padding: "6px 10px",
          background: "rgba(245,166,35,0.16)",
          borderBottom: "1px solid #f5a623",
          display: "flex",
          justifyContent: "space-between",
          alignItems: "center",
          gap: "8px",
        }}
      >
        <span style={{ fontSize: "12px" }}>Party disconnected after sleep/resume</span>
        <ButtonItem layout="inline" onClick={onRejoin}>
          Rejoin Party
        </ButtonItem>
      </Focusable>
    );
  }

  if (!voice.connected) return null;

  const speakers = voice.participants.filter((p) => p.speaking).map((p) => p.onlineId);

  return (
    <Focusable
      style={{
        padding: "6px 10px",
        background: "rgba(31,111,67,0.22)",
        borderBottom: "1px solid rgba(31,111,67,0.6)",
        display: "flex",
        justifyContent: "space-between",
        alignItems: "center",
        gap: "8px",
      }}
    >
      <div style={{ fontSize: "12px" }}>
        <strong>In Voice</strong>
        {speakers.length > 0 ? ` • Speaking: ${speakers.join(", ")}` : ""}
      </div>
      <div style={{ display: "flex", gap: "6px" }}>
        <ButtonItem
          layout="inline"
          onClick={async () => {
            await api.setVoiceControls({ selfMuted: !voice.selfMuted });
            onRefresh();
          }}
        >
          {voice.selfMuted ? "Unmute" : "Mute"}
        </ButtonItem>
        <ButtonItem
          layout="inline"
          onClick={async () => {
            await api.leaveParty();
            onRefresh();
          }}
        >
          Leave
        </ButtonItem>
      </div>
    </Focusable>
  );
};
