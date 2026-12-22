import { ButtonItem, PanelSection, PanelSectionRow, TextField } from "@decky/ui";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api/client";
import type { ChatMessage, ChatThread, Friend, SelfProfile } from "../types";
import { FocusItem } from "./FocusItem";

interface ChatsPaneProps {
  me?: SelfProfile;
  friends: Friend[];
  threads: ChatThread[];
  jumpLatestSignal: number;
  onRefresh: () => void;
}

const AvatarBadge: React.FC<{ name: string; url?: string; size?: number }> = ({
  name,
  url,
  size = 26,
}) => {
  if (url) {
    return (
      <img
        src={url}
        alt={name}
        style={{
          width: `${size}px`,
          height: `${size}px`,
          borderRadius: "50%",
          objectFit: "cover",
          flexShrink: 0,
          border: "1px solid rgba(255,255,255,0.16)",
        }}
      />
    );
  }
  return (
    <div
      style={{
        width: `${size}px`,
        height: `${size}px`,
        borderRadius: "50%",
        background: "#2d3748",
        color: "#fff",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        fontSize: `${Math.max(9, Math.floor(size / 2.8))}px`,
        fontWeight: 700,
        flexShrink: 0,
      }}
    >
      {(name || "?").slice(0, 2).toUpperCase()}
    </div>
  );
};

export const ChatsPane: React.FC<ChatsPaneProps> = ({
  me,
  friends,
  threads,
  jumpLatestSignal,
  onRefresh,
}) => {
  const [selectedGroupId, setSelectedGroupId] = useState<string>("");
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [nextCursor, setNextCursor] = useState<string>("");
  const [draft, setDraft] = useState("");
  const bottomRef = useRef<HTMLDivElement | null>(null);

  const avatarByOnlineId = useMemo(() => {
    const map = new Map<string, string>();
    if (me?.onlineId && me.avatarUrl) {
      map.set(me.onlineId.toLowerCase(), me.avatarUrl);
    }
    for (const f of friends) {
      if (f.onlineId && f.avatarUrl) {
        map.set(f.onlineId.toLowerCase(), f.avatarUrl);
      }
    }
    return map;
  }, [me, friends]);

  const activeThread = threads.find((t) => t.groupId === selectedGroupId);

  useEffect(() => {
    if (!selectedGroupId) return;
    let active = true;
    setNextCursor("");
    void api.getMessages(selectedGroupId, "").then((page) => {
      if (active && page?.messages) {
        setMessages([...page.messages].reverse());
        setNextCursor(page.nextCursor ?? "");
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

  const handleLoadOlder = async () => {
    if (!selectedGroupId || !nextCursor) return;
    const page = await api.getMessages(selectedGroupId, nextCursor);
    if (page?.messages) {
      setMessages((prev) => [...[...page.messages].reverse(), ...prev]);
      setNextCursor(page.nextCursor ?? "");
    }
  };

  const handleSend = async () => {
    if (!selectedGroupId || !draft.trim()) return;
    const body = draft.trim();
    const res = (await api.sendMessage(selectedGroupId, body)) as { ok?: boolean; error?: string };
    if (!res?.error) {
      setDraft("");
      const page = await api.getMessages(selectedGroupId, "");
      if (page?.messages) {
        setMessages([...page.messages].reverse());
        setNextCursor(page.nextCursor ?? "");
      }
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
            const others = t.members.filter(
              (m) => !me?.onlineId || m.toLowerCase() !== me.onlineId.toLowerCase()
            );
            const primaryName = others[0] || t.members[0] || "PS";
            const avatarUrl = avatarByOnlineId.get(primaryName.toLowerCase());
            const title = t.groupName || others.join(", ") || t.members.join(", ") || "Group Chat";

            return (
              <PanelSectionRow key={t.groupId}>
                <FocusItem
                  onActivate={() => setSelectedGroupId(t.groupId)}
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: "8px",
                    width: "100%",
                    padding: "8px",
                    marginBottom: "6px",
                    borderRadius: "8px",
                    background: "rgba(255,255,255,0.06)",
                    cursor: "pointer",
                    boxSizing: "border-box",
                  }}
                  focusedStyle={{ background: "rgba(0,112,209,0.35)" }}
                >
                  <AvatarBadge name={primaryName} url={avatarUrl} size={30} />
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
                      {title}
                      {t.unreadCount > 0 ? ` (${t.unreadCount})` : ""}
                    </div>
                    {t.lastMessage && (
                      <div
                        style={{
                          fontSize: "10px",
                          opacity: 0.7,
                          whiteSpace: "nowrap",
                          overflow: "hidden",
                          textOverflow: "ellipsis",
                        }}
                      >
                        {t.lastMessage}
                      </div>
                    )}
                  </div>
                </FocusItem>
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
      {nextCursor && (
        <PanelSectionRow>
          <ButtonItem layout="below" onClick={handleLoadOlder}>
            Load Older Messages
          </ButtonItem>
        </PanelSectionRow>
      )}
      <PanelSectionRow>
        <div
          style={{
            maxHeight: "230px",
            overflowY: "auto",
            width: "100%",
            fontSize: "12px",
            display: "flex",
            flexDirection: "column",
            gap: "6px",
            padding: "4px 0",
          }}
        >
          {messages.map((m) => {
            const senderAvatar = avatarByOnlineId.get((m.senderOnlineId || "").toLowerCase());
            return (
              <FocusItem
                key={m.messageUid}
                scrollIntoViewOnFocus
                style={{
                  display: "flex",
                  alignItems: "flex-start",
                  gap: "6px",
                  background: "rgba(255,255,255,0.06)",
                  borderRadius: "6px",
                  padding: "6px 8px",
                  wordBreak: "break-word",
                }}
                focusedStyle={{ background: "rgba(0,112,209,0.28)" }}
              >
                <AvatarBadge name={m.senderOnlineId || "?"} url={senderAvatar} size={22} />
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div style={{ fontSize: "10px", opacity: 0.72, marginBottom: "2px" }}>
                    {m.senderOnlineId}
                  </div>
                  <div>{m.body}</div>
                </div>
              </FocusItem>
            );
          })}
          <div ref={bottomRef} />
        </div>
      </PanelSectionRow>
      <PanelSectionRow>
        <TextField label="Message" value={draft} onChange={(e) => setDraft(e.target.value)} />
      </PanelSectionRow>
      <PanelSectionRow>
        <ButtonItem layout="below" disabled={!draft.trim()} onClick={handleSend}>
          Send
        </ButtonItem>
      </PanelSectionRow>
    </PanelSection>
  );
};
