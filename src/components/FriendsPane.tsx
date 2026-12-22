import { ButtonItem, PanelSection, PanelSectionRow } from "@decky/ui";
import React from "react";
import { api } from "../api/client";
import type { Friend } from "../types";

interface FriendsPaneProps {
  friends: Friend[];
  onOpenChat: (friend: Friend) => void;
  onRefresh: () => void;
}

export const FriendsPane: React.FC<FriendsPaneProps> = ({ friends, onOpenChat, onRefresh }) => {
  return (
    <PanelSection title={`Online Friends (${friends.length})`}>
      {friends.length === 0 ? (
        <PanelSectionRow>
          <div style={{ fontSize: "12px", opacity: 0.65 }}>No friends online right now.</div>
        </PanelSectionRow>
      ) : (
        friends.map((f) => (
          <PanelSectionRow key={f.accountId}>
            <div
              style={{
                display: "flex",
                flexDirection: "column",
                gap: "6px",
                width: "100%",
                padding: "4px 0",
                borderBottom: "1px solid rgba(255,255,255,0.06)",
              }}
            >
              <div style={{ display: "flex", alignItems: "center", gap: "8px", minWidth: 0 }}>
                <div style={{ position: "relative", flexShrink: 0 }}>
                  {f.avatarUrl ? (
                    <img
                      src={f.avatarUrl}
                      alt={f.onlineId}
                      style={{
                        width: "34px",
                        height: "34px",
                        borderRadius: "50%",
                        objectFit: "cover",
                        display: "block",
                        border: "1px solid rgba(255,255,255,0.16)",
                      }}
                    />
                  ) : (
                    <div
                      style={{
                        width: "34px",
                        height: "34px",
                        borderRadius: "50%",
                        background: "#2d3748",
                        color: "#fff",
                        display: "flex",
                        alignItems: "center",
                        justifyContent: "center",
                        fontSize: "11px",
                        fontWeight: 700,
                      }}
                    >
                      {f.onlineId.slice(0, 2).toUpperCase()}
                    </div>
                  )}
                  <span
                    style={{
                      position: "absolute",
                      right: "-1px",
                      bottom: "-1px",
                      width: "9px",
                      height: "9px",
                      borderRadius: "50%",
                      background: f.onlineStatus === "busy" ? "#f85149" : "#3fb950",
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
                    {f.onlineId}
                  </div>
                  <div
                    style={{
                      fontSize: "11px",
                      opacity: 0.72,
                      whiteSpace: "nowrap",
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                    }}
                  >
                    {f.gameTitle ? f.gameTitle : f.onlineStatus === "busy" ? "Busy" : "Online"}
                    {f.inParty ? " • In Party" : ""}
                  </div>
                </div>
              </div>

              <ButtonItem layout="below" onClick={() => onOpenChat(f)}>
                Message
              </ButtonItem>
              {f.inParty && f.partyId && (
                <ButtonItem
                  layout="below"
                  onClick={async () => {
                    await api.joinParty(f.partyId!);
                    onRefresh();
                  }}
                >
                  Join Party
                </ButtonItem>
              )}
            </div>
          </PanelSectionRow>
        ))
      )}
    </PanelSection>
  );
};
