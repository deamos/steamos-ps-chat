import { ButtonItem, PanelSection, PanelSectionRow, TextField } from "@decky/ui";
import React, { useEffect, useRef, useState } from "react";
import { api } from "../api/client";
import type { ChatMessage, ChatThread } from "../types";

interface ChatsPaneProps {
  threads: ChatThread[];
  jumpLatestSignal: number;
  onRefresh: () => void;
}

export const ChatsPane: React.FC<ChatsPaneProps> = ({ threads, jumpLatestSignal, onRefresh }) => {
  const [selectedGroupId, setSelectedGroupId] = useState<string>(threads[0]?.groupId ?? "");
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [draft, setDraft] = useState("");
  const bottomRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!selectedGroupId && threads.length > 0) {
      setSelectedGroupId(threads[0].groupId);
    }
  }, [threads, selectedGroupId]);

  useEffect(() => {
    if (!selectedGroupId) return;
    let active = true;
    void api.getMessages(selectedGroupId, "").then((page) => {
      if (active && page?.messages) {
        setMessages(page.messages);
      }
    });
    return () => {
      active = false;
    };
  }, [selectedGroupId]);

  useEffect(() => {
    if (jumpLatestSignal > 0) {
      bottomRef.current?.scrollIntoView({ behavior: "smooth" });
    }
  }, [jumpLatestSignal]);

  const handleSend = async () => {
    if (!selectedGroupId || !draft.trim()) return;
    const body = draft.trim();
    setDraft("");
    await api.sendMessage(selectedGroupId, body);
    const page = await api.getMessages(selectedGroupId, "");
    if (page?.messages) setMessages(page.messages);
  };

  return (
    <div style={{ display: "grid", gridTemplateColumns: "140px 1fr", gap: "8px" }}>
      <PanelSection title="Groups">
        {threads.map((t) => (
          <PanelSectionRow key={t.groupId}>
            <ButtonItem layout="below" onClick={() => setSelectedGroupId(t.groupId)}>
              {t.groupName || t.members.join(", ")}
              {t.unreadCount > 0 ? ` (${t.unreadCount})` : ""}
            </ButtonItem>
          </PanelSectionRow>
        ))}
      </PanelSection>

      <PanelSection title="Chat">
        {selectedGroupId && (
          <PanelSectionRow>
            <ButtonItem
              layout="below"
              onClick={async () => {
                await api.startGroupVoice(selectedGroupId);
                onRefresh();
              }}
            >
              Start / Join Group Voice
            </ButtonItem>
          </PanelSectionRow>
        )}
        <PanelSectionRow>
          <div style={{ maxHeight: "220px", overflowY: "auto", width: "100%", fontSize: "12px" }}>
            {messages.map((m) => (
              <div key={m.messageUid} style={{ marginBottom: "6px" }}>
                <strong>{m.senderOnlineId}:</strong> {m.body}
              </div>
            ))}
            <div ref={bottomRef} />
          </div>
        </PanelSectionRow>
        <PanelSectionRow>
          <TextField
            label="Message (Steam OSK)"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
        </PanelSectionRow>
        <PanelSectionRow>
          <ButtonItem layout="below" disabled={!draft.trim()} onClick={handleSend}>
            Send
          </ButtonItem>
        </PanelSectionRow>
      </PanelSection>
    </div>
  );
};
