import { Focusable, PanelSection, PanelSectionRow, TextField } from "@decky/ui";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api/client";
import type { ChatMessage, ChatThread, Friend, SelfProfile } from "../types";
import { FocusItem } from "./FocusItem";

interface ChatsPaneProps {
  me?: SelfProfile;
  friends: Friend[];
  avatarCache?: Record<string, string>;
  threads: ChatThread[];
  threadsError?: string;
  selectedGroupId: string;
  onSelectGroup: (groupId: string) => void;
  onVoiceStarted: () => void;
  jumpLatestSignal: number;
  onRefresh: () => void | Promise<void>;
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
  avatarCache,
  threads,
  threadsError,
  selectedGroupId,
  onSelectGroup,
  onVoiceStarted,
  jumpLatestSignal,
  onRefresh,
}) => {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [nextCursor, setNextCursor] = useState<string>("");
  const [loadingMessages, setLoadingMessages] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState("");
  const [startingVoice, setStartingVoice] = useState(false);
  const [voiceError, setVoiceError] = useState("");
  const [draft, setDraft] = useState("");
  const listRef = useRef<HTMLDivElement | null>(null);
  const bottomRef = useRef<HTMLDivElement | null>(null);

  const handleRefresh = async () => {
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
    if (avatarCache) {
      for (const [k, v] of Object.entries(avatarCache)) {
        if (k && v) map.set(k.toLowerCase(), v);
      }
    }
    if (me?.onlineId && me.avatarUrl) {
      map.set(me.onlineId.toLowerCase(), me.avatarUrl);
    }
    for (const f of friends) {
      if (f.onlineId && f.avatarUrl) {
        map.set(f.onlineId.toLowerCase(), f.avatarUrl);
      }
    }
    return map;
  }, [avatarCache, me, friends]);

  const activeThread = threads.find((t) => t.groupId === selectedGroupId);

  useEffect(() => {
    if (!selectedGroupId) return;
    let active = true;
    setMessages([]);
    setNextCursor("");
    setLoadError("");
    setSendError("");
    setVoiceError("");
    setLoadingMessages(true);
    void api
      .getMessages(selectedGroupId, "")
      .then((page) => {
        if (!active) return;
        const maybeErr = (page as { error?: string } | undefined)?.error;
        if (maybeErr) {
          setLoadError(maybeErr);
          return;
        }
        if (Array.isArray(page?.messages)) {
          setMessages([...page.messages].reverse());
          setNextCursor(page.nextCursor ?? "");
          setTimeout(() => {
            if (listRef.current) {
              listRef.current.scrollTop = listRef.current.scrollHeight;
            }
          }, 30);
        }
      })
      .catch((err) => {
        if (active) setLoadError(String(err));
      })
      .finally(() => {
        if (active) setLoadingMessages(false);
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
    if (!selectedGroupId || !nextCursor || loadingOlder) return;
    setLoadingOlder(true);
    try {
      const page = await api.getMessages(selectedGroupId, nextCursor);
      if (Array.isArray(page?.messages) && page.messages.length > 0) {
        let addedCount = 0;
        setMessages((prev) => {
          const seen = new Set(prev.map((m) => m.messageUid));
          const older = [...page.messages].reverse().filter((m) => !seen.has(m.messageUid));
          addedCount = older.length;
          return [...older, ...prev];
        });
        setNextCursor(addedCount > 0 && page.nextCursor !== nextCursor ? (page.nextCursor ?? "") : "");
      } else {
        setNextCursor("");
      }
    } finally {
      setLoadingOlder(false);
    }
  };

  const handleSend = async () => {
    if (!selectedGroupId || !draft.trim() || sending) return;
    const body = draft.trim();
    setSending(true);
    setSendError("");
    try {
      const res = (await api.sendMessage(selectedGroupId, body)) as { ok?: boolean; error?: string };
      if (res?.error) {
        setSendError(res.error);
      } else {
        setDraft("");
        const page = await api.getMessages(selectedGroupId, "");
        if (Array.isArray(page?.messages)) {
          setMessages([...page.messages].reverse());
          setNextCursor(page.nextCursor ?? "");
          setTimeout(() => {
            if (listRef.current) {
              listRef.current.scrollTop = listRef.current.scrollHeight;
            }
          }, 30);
        }
      }
    } catch (e) {
      setSendError(String(e));
    } finally {
      setSending(false);
    }
  };

  const handleStartVoice = async () => {
    if (!selectedGroupId || startingVoice) return;
    setStartingVoice(true);
    setVoiceError("");
    try {
      const res = (await api.startGroupVoice(selectedGroupId)) as {
        partySessionId?: string;
        error?: string;
      };
      if (res?.error) {
        setVoiceError(res.error);
      } else {
        await onRefresh();
        onVoiceStarted();
      }
    } catch (e) {
      setVoiceError(String(e));
    } finally {
      setStartingVoice(false);
    }
  };

  if (!selectedGroupId) {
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
              Chats ({threads.length})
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
        {threadsError && (
          <PanelSectionRow>
            <div style={{ fontSize: "11px", color: "#ff6b6b", wordBreak: "break-word" }}>
              Failed to load chats: {threadsError}
            </div>
          </PanelSectionRow>
        )}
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
                  onActivate={() => onSelectGroup(t.groupId)}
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

  const others = (activeThread?.members ?? []).filter(
    (m) => !me?.onlineId || m.toLowerCase() !== me.onlineId.toLowerCase()
  );
  const chatTitle =
    activeThread?.groupName || others.join(", ") || activeThread?.members.join(", ") || "Chat";

  return (
    <PanelSection>
      <PanelSectionRow>
        <Focusable
          flow-children="horizontal"
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            gap: "6px",
            width: "100%",
            paddingBottom: "4px",
            borderBottom: "1px solid rgba(255,255,255,0.08)",
            boxSizing: "border-box",
          }}
        >
          <FocusItem
            onActivate={() => onSelectGroup("")}
            style={{
              background: "rgba(255,255,255,0.12)",
              color: "#fff",
              borderRadius: "6px",
              padding: "4px 8px",
              fontSize: "10px",
              fontWeight: 600,
              flexShrink: 0,
              cursor: "pointer",
            }}
            focusedStyle={{ background: "#0070d1" }}
          >
            ← Back
          </FocusItem>
          <div
            style={{
              fontSize: "12px",
              fontWeight: 700,
              minWidth: 0,
              flex: 1,
              textAlign: "center",
              whiteSpace: "nowrap",
              overflow: "hidden",
              textOverflow: "ellipsis",
            }}
          >
            {chatTitle}
          </div>
          <FocusItem
            onActivate={() => void handleStartVoice()}
            style={{
              background: startingVoice ? "rgba(35,134,54,0.8)" : "rgba(31,111,67,0.45)",
              color: "#fff",
              borderRadius: "6px",
              padding: "4px 8px",
              fontSize: "10px",
              fontWeight: 600,
              flexShrink: 0,
              cursor: "pointer",
            }}
            focusedStyle={{ background: "#238636" }}
          >
            {startingVoice ? "Starting..." : "🎙 Voice"}
          </FocusItem>
        </Focusable>
      </PanelSectionRow>

      {voiceError && (
        <PanelSectionRow>
          <div style={{ fontSize: "10px", color: "#ff6b6b", wordBreak: "break-word" }}>
            Voice failed: {voiceError}
          </div>
        </PanelSectionRow>
      )}

      {nextCursor && (
        <PanelSectionRow>
          <Focusable
            flow-children="horizontal"
            style={{ display: "flex", justifyContent: "center", width: "100%", padding: "2px 0" }}
          >
            <FocusItem
              onActivate={() => void handleLoadOlder()}
              style={{
                background: loadingOlder ? "rgba(0,112,209,0.45)" : "rgba(255,255,255,0.1)",
                color: "#fff",
                borderRadius: "10px",
                padding: "3px 12px",
                fontSize: "10px",
                fontWeight: 600,
                cursor: "pointer",
              }}
              focusedStyle={{ background: "#0070d1" }}
            >
              {loadingOlder ? "Loading..." : "↑ Load Older"}
            </FocusItem>
          </Focusable>
        </PanelSectionRow>
      )}

      <PanelSectionRow>
        <div
          ref={listRef}
          style={{
            maxHeight: "260px",
            overflowY: "auto",
            width: "100%",
            fontSize: "12px",
            padding: "4px 0",
          }}
        >
          <Focusable
            flow-children="column"
            style={{
              display: "flex",
              flexDirection: "column",
              gap: "6px",
              width: "100%",
            }}
          >
            {loadingMessages ? (
              <div style={{ fontSize: "11px", opacity: 0.6, textAlign: "center", padding: "12px 0" }}>
                Loading messages...
              </div>
            ) : loadError ? (
              <div style={{ fontSize: "11px", color: "#ff6b6b", textAlign: "center", padding: "12px 0", wordBreak: "break-word" }}>
                Failed to load messages: {loadError}
              </div>
            ) : messages.length === 0 ? (
              <div style={{ fontSize: "11px", opacity: 0.6, textAlign: "center", padding: "12px 0" }}>
                No messages yet.
              </div>
            ) : (
              messages.map((m) => {
                const isMe =
                  !!me?.onlineId &&
                  (m.senderOnlineId || "").toLowerCase() === me.onlineId.toLowerCase();
                const senderAvatar = avatarByOnlineId.get((m.senderOnlineId || "").toLowerCase());
                return (
                  <FocusItem
                    key={m.messageUid}
                    scrollIntoViewOnFocus
                    style={{
                      display: "flex",
                      alignItems: "flex-start",
                      gap: "6px",
                      background: isMe ? "rgba(0,112,209,0.2)" : "rgba(255,255,255,0.06)",
                      borderRadius: "8px",
                      padding: "6px 8px",
                      wordBreak: "break-word",
                    }}
                    focusedStyle={{ background: "rgba(0,112,209,0.38)" }}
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
              })
            )}
            <div ref={bottomRef} />
          </Focusable>
        </div>
      </PanelSectionRow>

      <PanelSectionRow>
        <TextField label="Message" value={draft} onChange={(e) => setDraft(e.target.value)} />
      </PanelSectionRow>

      {sendError && (
        <PanelSectionRow>
          <div style={{ fontSize: "10px", color: "#ff6b6b", wordBreak: "break-word" }}>
            Send failed: {sendError}
          </div>
        </PanelSectionRow>
      )}

      <PanelSectionRow>
        <Focusable
          flow-children="horizontal"
          style={{ display: "flex", justifyContent: "flex-end", width: "100%", paddingTop: "2px" }}
        >
          <FocusItem
            onActivate={() => void handleSend()}
            style={{
              background: draft.trim() && !sending ? "#0070d1" : "rgba(255,255,255,0.1)",
              color: "#fff",
              opacity: draft.trim() && !sending ? 1 : 0.5,
              borderRadius: "6px",
              padding: "5px 14px",
              fontSize: "11px",
              fontWeight: 600,
              cursor: "pointer",
            }}
            focusedStyle={{ background: "#1b8bf0" }}
          >
            {sending ? "Sending..." : "Send"}
          </FocusItem>
        </Focusable>
      </PanelSectionRow>
    </PanelSection>
  );
};
