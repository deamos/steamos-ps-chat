import { ButtonItem, PanelSection, PanelSectionRow, TextField, ToggleField } from "@decky/ui";
import React, { useState } from "react";
import { api } from "../api/client";
import type { Friend, PartyInvite, PartySummary } from "../types";

interface PartiesPaneProps {
  openParties: PartySummary[];
  pendingInvites: PartyInvite[];
  friends: Friend[];
  onRefresh: () => void;
}

export const PartiesPane: React.FC<PartiesPaneProps> = ({
  openParties,
  pendingInvites,
  friends,
  onRefresh,
}) => {
  const [partyName, setPartyName] = useState("");
  const [isOpen, setIsOpen] = useState(true);
  const [selectedFriends, setSelectedFriends] = useState<string[]>([]);

  const toggleFriend = (accountId: string) => {
    setSelectedFriends((prev) =>
      prev.includes(accountId) ? prev.filter((id) => id !== accountId) : [...prev, accountId]
    );
  };

  const handleCreate = async () => {
    await api.createParty(partyName.trim() || "Steam Deck Party", isOpen, isOpen ? [] : selectedFriends);
    setPartyName("");
    setSelectedFriends([]);
    onRefresh();
  };

  return (
    <div>
      {pendingInvites.length > 0 && (
        <PanelSection title={`Pending Invites (${pendingInvites.length})`}>
          {pendingInvites.map((inv) => (
            <PanelSectionRow key={inv.invitationId}>
              <div style={{ display: "flex", flexDirection: "column", gap: "4px", width: "100%" }}>
                <div style={{ fontSize: "12px" }}>
                  <strong>{inv.partyName || "Closed Party"}</strong> from {inv.fromOnlineId}
                </div>
                <div style={{ display: "flex", gap: "6px" }}>
                  <ButtonItem
                    layout="inline"
                    onClick={async () => {
                      await api.respondInvite(inv.invitationId, true, inv.partySessionId);
                      onRefresh();
                    }}
                  >
                    Accept
                  </ButtonItem>
                  <ButtonItem
                    layout="inline"
                    onClick={async () => {
                      await api.respondInvite(inv.invitationId, false, inv.partySessionId);
                      onRefresh();
                    }}
                  >
                    Decline
                  </ButtonItem>
                </div>
              </div>
            </PanelSectionRow>
          ))}
        </PanelSection>
      )}

      <PanelSection title={`Open Parties (${openParties.length})`}>
        {openParties.length === 0 ? (
          <PanelSectionRow>
            <div style={{ fontSize: "12px", opacity: 0.7 }}>No open parties right now.</div>
          </PanelSectionRow>
        ) : (
          openParties.map((p) => (
            <PanelSectionRow key={p.partySessionId}>
              <ButtonItem
                layout="below"
                label={`${p.partyName || "Open Party"} (${p.members.length}/${p.maxMembers || 8})`}
                onClick={async () => {
                  await api.joinParty(p.partySessionId);
                  onRefresh();
                }}
              >
                Join Party
              </ButtonItem>
            </PanelSectionRow>
          ))
        )}
      </PanelSection>

      <PanelSection title="Create Party">
        <PanelSectionRow>
          <TextField label="Party Name" value={partyName} onChange={(e) => setPartyName(e.target.value)} />
        </PanelSectionRow>
        <PanelSectionRow>
          <ToggleField label="Open Party" checked={isOpen} onChange={setIsOpen} />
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
          <ButtonItem layout="below" onClick={handleCreate}>
            Create & Join Party
          </ButtonItem>
        </PanelSectionRow>
      </PanelSection>
    </div>
  );
};
