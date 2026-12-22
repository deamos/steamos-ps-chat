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
          <div style={{ fontSize: "12px", opacity: 0.7 }}>No friends online.</div>
        </PanelSectionRow>
      ) : (
        friends.map((f) => (
          <PanelSectionRow key={f.accountId}>
            <div style={{ display: "flex", flexDirection: "column", gap: "4px", width: "100%" }}>
              <div style={{ fontSize: "13px", fontWeight: 600 }}>{f.onlineId}</div>
              <div style={{ fontSize: "11px", opacity: 0.75 }}>
                {f.gameTitle ? `Playing ${f.gameTitle}` : f.onlineStatus}
                {f.inParty ? " • In Party" : ""}
              </div>
              <div style={{ display: "flex", gap: "6px" }}>
                <ButtonItem layout="inline" onClick={() => onOpenChat(f)}>
                  Message
                </ButtonItem>
                {f.inParty && f.partyId && (
                  <ButtonItem
                    layout="inline"
                    onClick={async () => {
                      await api.joinParty(f.partyId!);
                      onRefresh();
                    }}
                  >
                    Join Party
                  </ButtonItem>
                )}
              </div>
            </div>
          </PanelSectionRow>
        ))
      )}
    </PanelSection>
  );
};
