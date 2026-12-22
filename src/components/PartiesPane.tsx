import { ButtonItem, PanelSection, PanelSectionRow, TextField, ToggleField } from "@decky/ui";
import React, { useState } from "react";
import { api } from "../api/client";
import type { Friend, PartyInvite, PartySummary } from "../types";

interface PartiesPaneProps {
  myOnlineId?: string;
  activeParty?: PartySummary;
  openParties: PartySummary[];
  pendingInvites: PartyInvite[];
  friends: Friend[];
  onRefresh: () => void;
}

export const PartiesPane: React.FC<PartiesPaneProps> = ({
  myOnlineId,
  activeParty,
  openParties,
  pendingInvites,
  friends,
  onRefresh,
}) => {
  const [partyName, setPartyName] = useState("");
  const [isOpen, setIsOpen] = useState(true);
  const [selectedFriends, setSelectedFriends] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const toggleFriend = (accountId: string) => {
    setSelectedFriends((prev) =>
      prev.includes(accountId) ? prev.filter((id) => id !== accountId) : [...prev, accountId]
    );
  };

  const handleCreate = async () => {
    setBusy(true);
    setError("");
    try {
      const fallbackName = myOnlineId ? `${myOnlineId}'s Party` : "PlayStation Party";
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
            <div style={{ fontSize: "13px", fontWeight: 600 }}>
              {activeParty.partyName || "PlayStation Party"}
            </div>
          </PanelSectionRow>
          <PanelSectionRow>
            <ButtonItem
              layout="below"
              onClick={async () => {
                await api.leaveParty();
                onRefresh();
              }}
            >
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

      <PanelSection title={`Open Parties (${openParties.length})`}>
        {openParties.length === 0 ? (
          <PanelSectionRow>
            <div style={{ fontSize: "12px", opacity: 0.65 }}>No open parties right now.</div>
          </PanelSectionRow>
        ) : (
          openParties.map((p) => (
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
            {busy ? "Creating Party..." : "Create Party"}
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
    </div>
  );
};
