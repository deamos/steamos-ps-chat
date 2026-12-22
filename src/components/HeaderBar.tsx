import { Focusable } from "@decky/ui";
import React from "react";
import type { OnlineStatus, SelfProfile, VoiceState } from "../types";

interface HeaderBarProps {
  me?: SelfProfile;
  onlineStatus: OnlineStatus;
  voice: VoiceState;
  onFocusVoice: () => void;
}

const STATUS_META: Record<OnlineStatus, { label: string; color: string }> = {
  online: { label: "Online", color: "#3fb950" },
  busy: { label: "Busy", color: "#f85149" },
  offline: { label: "Offline", color: "#8b949e" },
};

export const HeaderBar: React.FC<HeaderBarProps> = ({
  me,
  onlineStatus,
  voice,
  onFocusVoice,
}) => {
  const meta = STATUS_META[onlineStatus] ?? STATUS_META.offline;
  const initials = (me?.onlineId || "PS").slice(0, 2).toUpperCase();

  return (
    <Focusable
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "space-between",
        gap: "8px",
        padding: "8px 10px",
        borderBottom: "1px solid rgba(255,255,255,0.1)",
        background: "rgba(255,255,255,0.03)",
        boxSizing: "border-box",
        width: "100%",
      }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: "8px", minWidth: 0, flex: 1 }}>
        <div style={{ position: "relative", flexShrink: 0 }}>
          {me?.avatarUrl ? (
            <img
              src={me.avatarUrl}
              alt={me.onlineId}
              style={{
                width: "34px",
                height: "34px",
                borderRadius: "50%",
                objectFit: "cover",
                display: "block",
                border: "1px solid rgba(255,255,255,0.2)",
              }}
            />
          ) : (
            <div
              style={{
                width: "34px",
                height: "34px",
                borderRadius: "50%",
                background: "#0070d1",
                color: "#fff",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                fontSize: "12px",
                fontWeight: 700,
              }}
            >
              {initials}
            </div>
          )}
          <span
            style={{
              position: "absolute",
              right: "-1px",
              bottom: "-1px",
              width: "10px",
              height: "10px",
              borderRadius: "50%",
              background: meta.color,
              border: "2px solid #141923",
            }}
          />
        </div>

        <div style={{ minWidth: 0, flex: 1 }}>
          <div
            style={{
              fontSize: "13px",
              fontWeight: 600,
              whiteSpace: "nowrap",
              overflow: "hidden",
              textOverflow: "ellipsis",
            }}
          >
            {me?.onlineId || "PlayStation"}
          </div>
          <div
            style={{
              fontSize: "10px",
              opacity: 0.72,
              whiteSpace: "nowrap",
              overflow: "hidden",
              textOverflow: "ellipsis",
            }}
          >
            {me?.displayName ? `${me.displayName} • ${meta.label}` : meta.label}
          </div>
        </div>
      </div>

      {voice.connected && (
        <div
          onClick={onFocusVoice}
          style={{
            background: voice.selfMuted ? "#8b2c2c" : "#1f6f43",
            color: "#fff",
            borderRadius: "10px",
            padding: "3px 8px",
            fontSize: "10px",
            fontWeight: 600,
            flexShrink: 0,
            cursor: "pointer",
          }}
        >
          {voice.selfMuted ? "Muted" : "Live"} ({voice.participants.length + 1})
        </div>
      )}
    </Focusable>
  );
};
