import {
  ButtonItem,
  Focusable,
  PanelSection,
  PanelSectionRow,
  SliderField,
  TextField,
  ToggleField,
} from "@decky/ui";
import React, { useMemo, useState } from "react";
import { api } from "../api/client";
import type { Friend, PartyInvite, PartySummary, SelfProfile, VoiceState } from "../types";
import { FocusItem } from "./FocusItem";
import { formatMixLabel } from "./voiceHelpers";

interface PartiesPaneProps {
  me?: SelfProfile;
  activeParty?: PartySummary;
  voice: VoiceState;
  openParties: PartySummary[];
  pendingInvites: PartyInvite[];
  friends: Friend[];
  onSetAudioMix: (balance: number) => void;
  onLeave: () => void;
  onRefresh: () => void;
}

export const PartiesPane: React.FC<PartiesPaneProps> = ({
  me,
  activeParty,
  voice,
  openParties,
  pendingInvites,
  friends,
  onSetAudioMix,
  onLeave,
  onRefresh,
}) => {
  const [partyName, setPartyName] = useState("");
  const [isOpen, setIsOpen] = useState(true);
  const [selectedFriends, setSelectedFriends] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [showInviteFriends, setShowInviteFriends] = useState(false);
  const [invitingId, setInvitingId] = useState<string | null>(null);
  const [invitedIds, setInvitedIds] = useState<Record<string, boolean>>({});
  const [error, setError] = useState("");

  const handleRefreshParties = async () => {
    if (refreshing) return;
    setRefreshing(true);
    try {
      await Promise.resolve(onRefresh());
    } finally {
      setRefreshing(false);
    }
  };

  const avatarByOnlineId = useMemo(() => {
    const map = new Map<string, string>();
    if (me?.onlineId && me.avatarUrl) map.set(me.onlineId.toLowerCase(), me.avatarUrl);
    for (const f of friends) {
      if (f.onlineId && f.avatarUrl) map.set(f.onlineId.toLowerCase(), f.avatarUrl);
    }
    return map;
  }, [me, friends]);

  const joinableParties = useMemo(
    () => openParties.filter((p) => !activeParty || p.partySessionId !== activeParty.partySessionId),
    [openParties, activeParty]
  );

  const invitableFriends = useMemo(() => {
    if (!activeParty) return [];
    const memberIds = new Set(activeParty.members.map((m) => m.accountId).filter(Boolean));
    const memberNames = new Set(
      activeParty.members.map((m) => (m.onlineId || "").toLowerCase()).filter(Boolean)
    );
    return friends.filter(
      (f) =>
        f.accountId &&
        !memberIds.has(f.accountId) &&
        !memberNames.has((f.onlineId || "").toLowerCase())
    );
  }, [activeParty, friends]);

  const handleInviteFriend = async (friend: Friend) => {
    if (!activeParty || !friend.accountId || invitingId) return;
    setInvitingId(friend.accountId);
    setError("");
    try {
      const res = await api.inviteToParty(activeParty.partySessionId, [friend.accountId]);
      if (res?.error) {
        setError(res.error);
      } else {
        setInvitedIds((prev) => ({ ...prev, [friend.accountId]: true }));
      }
    } catch (e) {
      setError(String(e));
    } finally {
      setInvitingId(null);
    }
  };

  const toggleFriend = (accountId: string) => {
    setSelectedFriends((prev) =>
      prev.includes(accountId) ? prev.filter((id) => id !== accountId) : [...prev, accountId]
    );
  };

  const handleCreate = async () => {
    setBusy(true);
    setError("");
    try {
      const fallbackName = me?.onlineId ? `${me.onlineId}'s Party` : "PlayStation Party";
      const res = (await api.createParty(
        partyName.trim() || fallbackName,
        isOpen,
        isOpen ? [] : selectedFriends
      )) as PartySummary & { error?: string };
      if (res?.error) {
        setError(res.error);
      } else {
        setPartyName("");
        setSelectedFriends([]);
        onRefresh();
      }
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div style={{ width: "100%", boxSizing: "border-box" }}>
      {activeParty && (
        <PanelSection title="Current Party">
          <PanelSectionRow>
            <div
              style={{
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: "8px",
                width: "100%",
              }}
            >
              <div style={{ fontSize: "13px", fontWeight: 700, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis" }}>
                {activeParty.partyName || "PlayStation Party"}
              </div>
              <span
                style={{
                  fontSize: "10px",
                  fontWeight: 600,
                  padding: "2px 7px",
                  borderRadius: "10px",
                  background: voice.connected ? "#1f6f43" : "#6e4c13",
                  color: "#fff",
                  flexShrink: 0,
                }}
              >
                {voice.connected ? "Audio Connected" : "Audio Idle"}
              </span>
            </div>
          </PanelSectionRow>

          {!voice.connected && (
            <PanelSectionRow>
              <ButtonItem
                layout="below"
                onClick={async () => {
                  await api.joinParty(activeParty.partySessionId);
                  onRefresh();
                }}
              >
                Connect Audio
              </ButtonItem>
            </PanelSectionRow>
          )}

          {voice.lastError && !voice.connected && (
            <PanelSectionRow>
              <div style={{ fontSize: "10px", color: "#f5a623", wordBreak: "break-word" }}>
                Audio: {voice.lastError}
              </div>
            </PanelSectionRow>
          )}

          <PanelSectionRow>
            <ToggleField
              label={voice.selfMuted ? "Mic Muted" : voice.selfSpeaking ? "Mic Active (Talking)" : "Mic Active"}
              checked={!voice.selfMuted}
              onChange={async (micOn) => {
                await api.setVoiceControls({ selfMuted: !micOn });
                onRefresh();
              }}
            />
          </PanelSectionRow>

          <PanelSectionRow>
            <div style={{ width: "100%", display: "flex", flexDirection: "column", gap: "3px" }}>
              <div style={{ display: "flex", justifyContent: "space-between", fontSize: "10px", opacity: 0.78 }}>
                <span>Mic Input Level</span>
                <span>{voice.selfMuted ? "Muted" : `${voice.selfMicLevel ?? 0}%`}</span>
              </div>
              <div
                style={{
                  width: "100%",
                  height: "6px",
                  borderRadius: "3px",
                  background: "rgba(255,255,255,0.12)",
                  overflow: "hidden",
                }}
              >
                <div
                  style={{
                    width: `${voice.selfMuted ? 0 : Math.min(100, voice.selfMicLevel ?? 0)}%`,
                    height: "100%",
                    background: voice.selfSpeaking ? "#3fb950" : "#58a6ff",
                    transition: "width 120ms linear",
                  }}
                />
              </div>
            </div>
          </PanelSectionRow>

          <PanelSectionRow>
            <SliderField
              label={`Mix: ${formatMixLabel(voice.audioMixBalance)}`}
              min={0}
              max={100}
              step={5}
              value={Math.round(voice.audioMixBalance * 100)}
              onChange={(val) => onSetAudioMix(val / 100)}
            />
          </PanelSectionRow>

          <PanelSectionRow>
            <div style={{ width: "100%", display: "flex", flexDirection: "column", gap: "5px" }}>
              <div style={{ fontSize: "11px", opacity: 0.75, fontWeight: 600 }}>
                In Party ({Math.max(1, activeParty.members.length)}/{activeParty.maxMembers || 16})
              </div>
              {(() => {
                const members =
                  activeParty.members.length > 0
                    ? activeParty.members
                    : me?.onlineId
                      ? [
                          {
                            accountId: me.accountId,
                            onlineId: me.onlineId,
                            isHost: true,
                            muted: voice.selfMuted,
                            speaking: Boolean(voice.selfSpeaking),
                          },
                        ]
                      : [];
                const voiceByAcc = new Map(
                  (voice.participants ?? []).map((p) => [p.accountId, p])
                );
                const otherMembers = members.filter(
                  (mem) =>
                    !(
                      (me?.accountId && mem.accountId === me.accountId) ||
                      (me?.onlineId &&
                        (mem.onlineId || "").toLowerCase() === me.onlineId.toLowerCase())
                    )
                );
                const anyFallbackSpeaking = (voice.participants ?? []).some(
                  (p) => p.accountId.startsWith("ssrc:") && p.speaking
                );

                return members.map((m) => {
                  const isMe = Boolean(
                    (me?.accountId && m.accountId === me.accountId) ||
                      (me?.onlineId &&
                        (m.onlineId || "").toLowerCase() === me.onlineId.toLowerCase())
                  );
                  const vp = m.accountId ? voiceByAcc.get(m.accountId) : undefined;
                  const isMuted = isMe ? voice.selfMuted : Boolean(vp?.muted ?? m.muted);
                  const isSpeaking = isMe
                    ? Boolean(voice.connected && !voice.selfMuted && voice.selfSpeaking)
                    : Boolean(
                        vp?.speaking ||
                          m.speaking ||
                          (otherMembers.length === 1 && anyFallbackSpeaking)
                      );
                  const avatar = avatarByOnlineId.get((m.onlineId || "").toLowerCase());
                  return (
                    <div
                      key={m.accountId || m.onlineId}
                      style={{
                        display: "flex",
                        alignItems: "center",
                        gap: "8px",
                        padding: "4px 6px",
                        borderRadius: "6px",
                        background: isSpeaking
                          ? "rgba(63,185,80,0.16)"
                          : "rgba(255,255,255,0.05)",
                        border: isSpeaking
                          ? "1px solid rgba(63,185,80,0.55)"
                          : "1px solid transparent",
                        transition: "background 120ms ease, border-color 120ms ease",
                      }}
                    >
                      {avatar ? (
                        <img
                          src={avatar}
                          alt={m.onlineId}
                          style={{
                            width: "24px",
                            height: "24px",
                            borderRadius: "50%",
                            objectFit: "cover",
                            flexShrink: 0,
                            boxShadow: isSpeaking ? "0 0 0 2px #3fb950" : "none",
                          }}
                        />
                      ) : (
                        <div
                          style={{
                            width: "24px",
                            height: "24px",
                            borderRadius: "50%",
                            background: "#2d3748",
                            color: "#fff",
                            display: "flex",
                            alignItems: "center",
                            justifyContent: "center",
                            fontSize: "9px",
                            fontWeight: 700,
                            flexShrink: 0,
                            boxShadow: isSpeaking ? "0 0 0 2px #3fb950" : "none",
                          }}
                        >
                          {(m.onlineId || "PS").slice(0, 2).toUpperCase()}
                        </div>
                      )}
                      <div
                        style={{
                          fontSize: "12px",
                          fontWeight: isSpeaking ? 600 : 400,
                          flex: 1,
                          minWidth: 0,
                          overflow: "hidden",
                          textOverflow: "ellipsis",
                        }}
                      >
                        {m.onlineId}
                        {isMe ? " (You)" : ""}
                      </div>
                      <span
                        style={{
                          fontSize: "10px",
                          fontWeight: isSpeaking ? 700 : 500,
                          color: isMuted ? "#ff7b72" : isSpeaking ? "#3fb950" : "rgba(255,255,255,0.7)",
                          flexShrink: 0,
                        }}
                      >
                        {isMuted ? "Muted" : isSpeaking ? "🎙 Speaking" : "In Voice"}
                      </span>
                    </div>
                  );
                });
              })()}
            </div>
          </PanelSectionRow>

          {invitableFriends.length > 0 && (
            <PanelSectionRow>
              <div
                style={{
                  display: "flex",
                  flexDirection: "column",
                  gap: "8px",
                  width: "100%",
                  marginTop: "10px",
                  paddingTop: "10px",
                  paddingBottom: "4px",
                  borderTop: "1px solid rgba(255,255,255,0.08)",
                }}
              >
                <Focusable
                  flow-children="horizontal"
                  style={{ display: "flex", justifyContent: "space-between", alignItems: "center", width: "100%" }}
                >
                  <span style={{ fontSize: "11px", fontWeight: 600, opacity: 0.78 }}>
                    Invite Friends ({invitableFriends.length})
                  </span>
                  <FocusItem
                    onActivate={() => setShowInviteFriends((v) => !v)}
                    style={{
                      background: "rgba(255,255,255,0.12)",
                      color: "#fff",
                      borderRadius: "6px",
                      padding: "3px 9px",
                      fontSize: "10px",
                      fontWeight: 600,
                      cursor: "pointer",
                    }}
                    focusedStyle={{ background: "#0070d1" }}
                  >
                    {showInviteFriends ? "Hide" : "+ Invite"}
                  </FocusItem>
                </Focusable>
                {showInviteFriends && (
                  <div style={{ display: "flex", flexDirection: "column", gap: "6px", width: "100%", paddingTop: "2px" }}>
                    {invitableFriends.map((f) => (
                      <Focusable
                        key={f.accountId}
                        flow-children="horizontal"
                        style={{
                          display: "flex",
                          alignItems: "center",
                          justifyContent: "space-between",
                          gap: "8px",
                          padding: "4px 6px",
                          borderRadius: "6px",
                          background: "rgba(255,255,255,0.05)",
                          width: "100%",
                          boxSizing: "border-box",
                        }}
                      >
                        <span
                          style={{
                            fontSize: "11px",
                            flex: 1,
                            minWidth: 0,
                            overflow: "hidden",
                            textOverflow: "ellipsis",
                            whiteSpace: "nowrap",
                          }}
                        >
                          {f.onlineId}
                        </span>
                        <FocusItem
                          onActivate={() => void handleInviteFriend(f)}
                          style={{
                            background: invitedIds[f.accountId]
                              ? "rgba(31,111,67,0.65)"
                              : "rgba(35,134,54,0.45)",
                            color: "#fff",
                            borderRadius: "6px",
                            padding: "3px 9px",
                            fontSize: "10px",
                            fontWeight: 600,
                            cursor: "pointer",
                            flexShrink: 0,
                          }}
                          focusedStyle={{ background: "#238636" }}
                        >
                          {invitingId === f.accountId
                            ? "..."
                            : invitedIds[f.accountId]
                              ? "Invited"
                              : "Invite"}
                        </FocusItem>
                      </Focusable>
                    ))}
                  </div>
                )}
              </div>
            </PanelSectionRow>
          )}

          <PanelSectionRow>
            <ButtonItem layout="below" onClick={onLeave}>
              Leave Party
            </ButtonItem>
          </PanelSectionRow>
        </PanelSection>
      )}

      {pendingInvites.length > 0 && (
        <PanelSection title={`Pending Invites (${pendingInvites.length})`}>
          {pendingInvites.map((inv) => (
            <PanelSectionRow key={inv.invitationId}>
              <div style={{ display: "flex", flexDirection: "column", gap: "4px", width: "100%" }}>
                <div style={{ fontSize: "12px" }}>
                  <strong>{inv.partyName || "Closed Party"}</strong> from {inv.fromOnlineId}
                </div>
                <ButtonItem
                  layout="below"
                  onClick={async () => {
                    await api.respondInvite(inv.invitationId, true, inv.partySessionId);
                    onRefresh();
                  }}
                >
                  Accept Invite
                </ButtonItem>
                <ButtonItem
                  layout="below"
                  onClick={async () => {
                    await api.respondInvite(inv.invitationId, false, inv.partySessionId);
                    onRefresh();
                  }}
                >
                  Decline
                </ButtonItem>
              </div>
            </PanelSectionRow>
          ))}
        </PanelSection>
      )}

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
              Open Parties ({joinableParties.length})
            </span>
            <FocusItem
              onActivate={() => void handleRefreshParties()}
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
        {joinableParties.length === 0 ? (
          <PanelSectionRow>
            <div style={{ fontSize: "12px", opacity: 0.65 }}>No other open parties right now.</div>
          </PanelSectionRow>
        ) : (
          joinableParties.map((p) => (
            <PanelSectionRow key={p.partySessionId}>
              <ButtonItem
                layout="below"
                label={`${p.partyName || "PlayStation Party"} (${p.members.length}/${p.maxMembers || 16})`}
                onClick={async () => {
                  setError("");
                  const res = (await api.joinParty(p.partySessionId)) as PartySummary & {
                    error?: string;
                  };
                  if (res?.error) {
                    setError(res.error);
                  } else {
                    onRefresh();
                  }
                }}
              >
                Join Party
              </ButtonItem>
            </PanelSectionRow>
          ))
        )}
      </PanelSection>

      {!activeParty && (
        <PanelSection title="Start a Party">
          <PanelSectionRow>
            <TextField
              label="Party Name (Optional)"
              value={partyName}
              onChange={(e) => setPartyName(e.target.value)}
            />
          </PanelSectionRow>
          <PanelSectionRow>
            <ToggleField label="Open to Friends" checked={isOpen} onChange={setIsOpen} />
          </PanelSectionRow>
          {!isOpen &&
            friends.map((f) => (
              <PanelSectionRow key={f.accountId}>
                <ToggleField
                  label={`Invite ${f.onlineId}`}
                  checked={selectedFriends.includes(f.accountId)}
                  onChange={() => toggleFriend(f.accountId)}
                />
              </PanelSectionRow>
            ))}
          <PanelSectionRow>
            <ButtonItem layout="below" disabled={busy} onClick={handleCreate}>
              {busy ? "Creating Party..." : "Create & Join Party"}
            </ButtonItem>
          </PanelSectionRow>
          {error && (
            <PanelSectionRow>
              <div style={{ fontSize: "11px", color: "#ff6b6b", wordBreak: "break-word" }}>
                {error}
              </div>
            </PanelSectionRow>
          )}
        </PanelSection>
      )}
    </div>
  );
};
