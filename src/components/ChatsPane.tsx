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
  const [selectedGroupId, setSelectedGroupId] = useState<string>("");
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [draft, setDraft] = useState("");
  const bottomRef = useRef<HTMLDivElement | null>(null);

  const activeThread = threads.find((t) => t.groupId === selectedGroupId);

  useEffect(() => {
    if (!selectedGroupId) return;
    let active = true;
    void api.getMessages(selectedGroupId, "").then((page) => {
      if (active && page?.messages) {
        setMessages([...page.messages].reverse());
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
    const res = (await api.sendMessage(selectedGroupId, body)) as { ok?: boolean; error?: string };
    if (!res?.error) {
      setDraft("");
      const page = await api.getMessages(selectedGroupId, "");
      if (page?.messages) setMessages([...page.messages].reverse());
    }
  };

  if (!selectedGroupId) {
    return (
      <PanelSection title={`Chats (${threads.length})`}>
        {threads.length === 0 ? (
          <PanelSectionRow>
            <div style={{ fontSize: "12px", opacity: 0.65 }}>No chat groups found.</div>
          </PanelSectionRow>
        ) : (
          threads.map((t) => {
            const title = t.groupName || t.members.join(", ") || "Group Chat";
            return (
              <PanelSectionRow key={t.groupId}>
                <ButtonItem
                  layout="below"
                  label={title}
                  description={t.lastMessage || undefined}
                  onClick={() => setSelectedGroupId(t.groupId)}
                >
                  Open Chat{t.unreadCount > 0 ? ` (${t.unreadCount})` : ""}
                </ButtonItem>
              </PanelSectionRow>
            );
          })
        )}
      </PanelSection>
    );
  }

  return (
    <PanelSection title={activeThread?.groupName || activeThread?.members.join(", ") || "Chat"}>
      <PanelSectionRow>
        <ButtonItem layout="below" onClick={() => setSelectedGroupId("")}>
          ← Back to Chats
        </ButtonItem>
      </PanelSectionRow>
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
      <PanelSectionRow>
        <div
          style={{
            maxHeight: "220px",
            overflowY: "auto",
            width: "100%",
            fontSize: "12px",
            display: "flex",
            flexDirection: "column",
            gap: "6px",
            padding: "4px 0",
          }}
        >
          {messages.map((m) => (
            <div
              key={m.messageUid}
              style={{
                background: "rgba(255,255,255,0.05)",
                borderRadius: "6px",
                padding: "6px 8px",
                wordBreak: "break-word",
              }}
            >
              <div style={{ fontSize: "10px", opacity: 0.7, marginBottom: "2px" }}>
                {m.senderOnlineId}
              </div>
              <div>{m.body}</div>
            </div>
          ))}
          <div ref={bottomRef} />
        </div>
      </PanelSectionRow>
      <PanelSectionRow>
        <TextField
          label="Message"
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
  );
};
