import { Dropdown, Focusable } from "@decky/ui";
import React from "react";
import type { OnlineStatus, VoiceState } from "../types";

interface HeaderBarProps {
  onlineStatus: OnlineStatus;
  presenceWriteDegraded: boolean;
  voice: VoiceState;
  onChangeStatus: (status: OnlineStatus) => void;
  onFocusVoice: () => void;
}

const STATUS_OPTIONS = [
  { data: "online" as OnlineStatus, label: "● Online" },
  { data: "busy" as OnlineStatus, label: "● Busy" },
  { data: "offline" as OnlineStatus, label: "○ Appear Offline" },
];

export const HeaderBar: React.FC<HeaderBarProps> = ({
  onlineStatus,
  presenceWriteDegraded,
  voice,
  onChangeStatus,
  onFocusVoice,
}) => {
  return (
    <Focusable
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "space-between",
        gap: "8px",
        padding: "8px 10px",
        borderBottom: "1px solid rgba(255,255,255,0.12)",
      }}
    >
      <div style={{ minWidth: "150px", flex: 1 }}>
        <Dropdown
          rgOptions={STATUS_OPTIONS}
          selectedOption={onlineStatus}
          disabled={presenceWriteDegraded}
          onChange={(opt) => onChangeStatus(opt.data)}
        />
        {presenceWriteDegraded && (
          <div style={{ fontSize: "10px", color: "#f5a623", marginTop: "2px" }}>
            Status read-only (PSN endpoint restricted)
          </div>
        )}
      </div>
      {voice.connected && (
        <button
          type="button"
          onClick={onFocusVoice}
          style={{
            background: voice.selfMuted ? "#8b2c2c" : "#1f6f43",
            color: "#fff",
            border: "none",
            borderRadius: "12px",
            padding: "4px 10px",
            fontSize: "11px",
            cursor: "pointer",
          }}
        >
          {voice.selfMuted ? "Muted" : "Live"} ({voice.participants.length + 1})
        </button>
      )}
    </Focusable>
  );
};
