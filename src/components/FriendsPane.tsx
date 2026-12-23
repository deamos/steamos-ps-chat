import { Focusable, PanelSection, PanelSectionRow } from "@decky/ui";
import React, { useMemo, useState } from "react";
import { api } from "../api/client";
import type { Friend, PartySummary } from "../types";
import { FocusItem } from "./FocusItem";

interface FriendsPaneProps {
  friends: Friend[];
  activeParty?: PartySummary;
  onOpenChat: (friend: Friend) => void;
  onRefresh: () => void | Promise<void>;
}

export const FriendsPane: React.FC<FriendsPaneProps> = ({
  friends,
  activeParty,
  onOpenChat,
  onRefresh,
}) => {
  const [refreshing, setRefreshing] = useState(false);
  const [invitingId, setInvitingId] = useState<string | null>(null);
  const [invitedIds, setInvitedIds] = useState<Record<string, boolean>>({});
  const [inviteError, setInviteError] = useState("");

  const activeMemberIds = useMemo(() => {
    const ids = new Set<string>();
    const names = new Set<string>();
    for (const m of activeParty?.members ?? []) {
      if (m.accountId) ids.add(m.accountId);
      if (m.onlineId) names.add(m.onlineId.toLowerCase());
    }
    return { ids, names };
  }, [activeParty]);

  const handleInvite = async (friend: Friend) => {
    if (!activeParty || !friend.accountId || invitingId) return;
    setInvitingId(friend.accountId);
    setInviteError("");
    try {
      const res = await api.inviteToParty(activeParty.partySessionId, [friend.accountId]);
      if (res?.error) {
        setInviteError(res.error);
      } else {
        setInvitedIds((prev) => ({ ...prev, [friend.accountId]: true }));
      }
    } catch (e) {
      setInviteError(String(e));
    } finally {
      setInvitingId(null);
    }
  };

  const handleRefresh = async () => {
    if (refreshing) return;
    setRefreshing(true);
    try {
      await Promise.resolve(onRefresh());
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <PanelSection>
      <PanelSectionRow>
        <Focusable
          flow-children="horizontal"
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            width: "100%",
            paddingBottom: "2px",
          }}
        >
          <span style={{ fontSize: "12px", fontWeight: 700, textTransform: "uppercase", opacity: 0.78 }}>
            Online Friends ({friends.length})
          </span>
          <FocusItem
            onActivate={() => void handleRefresh()}
            style={{
              background: refreshing ? "rgba(0,112,209,0.5)" : "rgba(255,255,255,0.12)",
              color: "#fff",
              borderRadius: "6px",
              padding: "3px 9px",
              fontSize: "10px",
              fontWeight: 600,
              cursor: "pointer",
            }}
            focusedStyle={{ background: "#0070d1" }}
          >
            {refreshing ? "Refreshing..." : "↻ Refresh"}
          </FocusItem>
        </Focusable>
      </PanelSectionRow>
      {inviteError && (
        <PanelSectionRow>
          <div style={{ fontSize: "10px", color: "#ff6b6b", wordBreak: "break-word" }}>
            Invite failed: {inviteError}
          </div>
        </PanelSectionRow>
      )}
      {friends.length === 0 ? (
        <PanelSectionRow>
          <div style={{ fontSize: "12px", opacity: 0.65 }}>No friends online right now.</div>
        </PanelSectionRow>
      ) : (
        friends.map((f) => (
          <PanelSectionRow key={f.accountId}>
            <Focusable
              flow-children="horizontal"
              style={{
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: "8px",
                width: "100%",
                padding: "4px 0",
                borderBottom: "1px solid rgba(255,255,255,0.06)",
                boxSizing: "border-box",
              }}
            >
              <div style={{ display: "flex", alignItems: "center", gap: "8px", minWidth: 0, flex: 1 }}>
                <div style={{ position: "relative", flexShrink: 0 }}>
                  {f.avatarUrl ? (
                    <img
                      src={f.avatarUrl}
                      alt={f.onlineId}
                      style={{
                        width: "30px",
                        height: "30px",
                        borderRadius: "50%",
                        objectFit: "cover",
                        display: "block",
                        border: "1px solid rgba(255,255,255,0.16)",
                      }}
                    />
                  ) : (
                    <div
                      style={{
                        width: "30px",
                        height: "30px",
                        borderRadius: "50%",
                        background: "#2d3748",
                        color: "#fff",
                        display: "flex",
                        alignItems: "center",
                        justifyContent: "center",
                        fontSize: "10px",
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
                      width: "8px",
                      height: "8px",
                      borderRadius: "50%",
                      background: f.onlineStatus === "busy" ? "#f85149" : "#3fb950",
                      border: "2px solid #141923",
                    }}
                  />
                </div>

                <div style={{ minWidth: 0, flex: 1 }}>
                  <div
                    style={{
                      fontSize: "12px",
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
                      fontSize: "10px",
                      opacity: 0.7,
                      whiteSpace: "nowrap",
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                    }}
                  >
                    {f.gameTitle ? f.gameTitle : f.onlineStatus === "busy" ? "Busy" : "Online"}
                    {f.inParty ? " • Party" : ""}
                  </div>
                </div>
              </div>

              <div style={{ display: "flex", gap: "6px", flexShrink: 0 }}>
                <FocusItem
                  onActivate={() => onOpenChat(f)}
                  style={{
                    background: "rgba(255,255,255,0.12)",
                    color: "#fff",
                    borderRadius: "6px",
                    padding: "5px 9px",
                    fontSize: "10px",
                    fontWeight: 600,
                    cursor: "pointer",
                  }}
                  focusedStyle={{ background: "#0070d1" }}
                >
                  Msg
                </FocusItem>
                {activeParty &&
                  f.accountId &&
                  !activeMemberIds.ids.has(f.accountId) &&
                  !activeMemberIds.names.has((f.onlineId || "").toLowerCase()) && (
                    <FocusItem
                      onActivate={() => void handleInvite(f)}
                      style={{
                        background: invitedIds[f.accountId]
                          ? "rgba(31,111,67,0.65)"
                          : "rgba(35,134,54,0.45)",
                        color: "#fff",
                        borderRadius: "6px",
                        padding: "5px 9px",
                        fontSize: "10px",
                        fontWeight: 600,
                        cursor: "pointer",
                      }}
                      focusedStyle={{ background: "#238636" }}
                    >
                      {invitingId === f.accountId
                        ? "..."
                        : invitedIds[f.accountId]
                          ? "Invited"
                          : "Invite"}
                    </FocusItem>
                  )}
                {f.inParty && f.partyId && (!activeParty || f.partyId !== activeParty.partySessionId) && (
                  <FocusItem
                    onActivate={async () => {
                      await api.joinParty(f.partyId!);
                      onRefresh();
                    }}
                    style={{
                      background: "#0070d1",
                      color: "#fff",
                      borderRadius: "6px",
                      padding: "5px 9px",
                      fontSize: "10px",
                      fontWeight: 600,
                      cursor: "pointer",
                    }}
                    focusedStyle={{ background: "#1b8bf0" }}
                  >
                    Join
                  </FocusItem>
                )}
              </div>
            </Focusable>
          </PanelSectionRow>
        ))
      )}
    </PanelSection>
  );
};
