import { definePlugin } from "@decky/api";
import { ButtonItem, Focusable, PanelSection } from "@decky/ui";
import React, { useState } from "react";
import { api } from "./api/client";
import { ActiveVoiceBanner } from "./components/ActiveVoiceBanner";
import { AuthView } from "./components/AuthView";
import { ChatsPane } from "./components/ChatsPane";
import { FriendsPane } from "./components/FriendsPane";
import { FocusItem } from "./components/FocusItem";
import { HeaderBar } from "./components/HeaderBar";
import { PartiesPane } from "./components/PartiesPane";
import { SettingsPane } from "./components/SettingsPane";
import { usePsnStore } from "./state/usePsnStore";
import type { Friend, MainTab } from "./types";

const TABS: { id: MainTab; label: string }[] = [
  { id: "parties", label: "Parties" },
  { id: "friends", label: "Friends" },
  { id: "chats", label: "Chats" },
  { id: "settings", label: "Settings" },
];

let cachedTab: MainTab = "parties";

const Content: React.FC = () => {
  const {
    state,
    loading,
    refresh,
    setAudioMix,
    leaveParty,
    rejoinParty,
  } = usePsnStore();
  const [tab, setTabState] = useState<MainTab>(() => cachedTab);
  const [selectedGroupId, setSelectedGroupId] = useState<string>("");
  const [jumpLatestSignal, setJumpLatestSignal] = useState(0);

  const setTab = (next: MainTab) => {
    cachedTab = next;
    setTabState(next);
  };

  const handleOpenFriendChat = async (friend: Friend) => {
    const target = (friend.onlineId || "").toLowerCase();
    const myId = (state.me?.onlineId || "").toLowerCase();
    const matchesFriend = (members: string[]) =>
      members.some((m) => m.toLowerCase() === target);
    // Prefer an existing 1-on-1 DM thread, then any group thread containing this friend.
    const exactDm = state.threads.find((t) => {
      if (!matchesFriend(t.members)) return false;
      const others = t.members.filter((m) => !myId || m.toLowerCase() !== myId);
      return others.length === 1;
    });
    const existing = exactDm ?? state.threads.find((t) => matchesFriend(t.members));
    if (existing) {
      setSelectedGroupId(existing.groupId);
      setTab("chats");
      return;
    }
    if (friend.accountId) {
      const created = await api.createDm(friend.accountId, friend.onlineId);
      if (created?.groupId) {
        setSelectedGroupId(created.groupId);
        setTab("chats");
        void refresh();
        return;
      }
    }
    setSelectedGroupId("");
    setTab("chats");
  };

  const cycleTab = (delta: number) => {
    const idx = TABS.findIndex((t) => t.id === tab);
    setTab(TABS[(idx + delta + TABS.length) % TABS.length].id);
  };

  if (loading) {
    return (
      <PanelSection title="PS Chat">
        <div style={{ fontSize: "12px", padding: "8px" }}>Connecting to PS Chat daemon...</div>
      </PanelSection>
    );
  }

  if (!state.authenticated) {
    return <AuthView settingsFilePath={state.settingsFilePath} onAuthenticated={refresh} />;
  }

  if (state.disconnected) {
    return (
      <div style={{ width: "100%", boxSizing: "border-box" }}>
        <HeaderBar
          me={state.me}
          onlineStatus="offline"
          voice={state.voice}
          onFocusVoice={() => setTab("parties")}
        />
        <PanelSection title="Disconnected">
          <div style={{ fontSize: "12px", opacity: 0.78, padding: "4px 0 8px" }}>
            Paused connection to PlayStation Network. Your login is still saved.
          </div>
          <ButtonItem
            layout="below"
            onClick={async () => {
              await api.connectPsn();
              await refresh();
            }}
          >
            Connect to PlayStation Network
          </ButtonItem>
          <ButtonItem
            layout="below"
            onClick={async () => {
              await api.signOut();
              await refresh();
            }}
          >
            Sign Out & Purge Tokens
          </ButtonItem>
        </PanelSection>
      </div>
    );
  }

  return (
    <Focusable
      onButtonDown={(e: { detail?: { button?: number } }) => {
        const btn = e?.detail?.button;
        if (btn === 5) cycleTab(-1); // L1
        if (btn === 6) cycleTab(1); // R1
        if (btn === 7) setTab("parties"); // L2 -> jump to active voice controls
        if (btn === 8) setJumpLatestSignal((n) => n + 1); // R2 -> jump to latest message
      }}
      style={{
        display: "flex",
        flexDirection: "column",
        gap: "4px",
        width: "100%",
        maxWidth: "100%",
        overflowX: "hidden",
        boxSizing: "border-box",
      }}
    >
      <HeaderBar
        me={state.me}
        onlineStatus={state.onlineStatus}
        voice={state.voice}
        onFocusVoice={() => setTab("parties")}
      />

      <ActiveVoiceBanner
        voice={state.voice}
        onLeave={leaveParty}
        onRejoin={rejoinParty}
        onRefresh={refresh}
      />

      <Focusable
        flow-children="horizontal"
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(4, minmax(0, 1fr))",
          gap: "4px",
          padding: "4px 8px",
          width: "100%",
          boxSizing: "border-box",
        }}
      >
        {TABS.map((t) => {
          const active = tab === t.id;
          return (
            <FocusItem
              key={t.id}
              onActivate={() => setTab(t.id)}
              style={{
                textAlign: "center",
                padding: "6px 2px",
                fontSize: "11px",
                fontWeight: active ? 700 : 500,
                borderRadius: "6px",
                background: active ? "#0070d1" : "rgba(255,255,255,0.07)",
                color: "#fff",
                cursor: "pointer",
                whiteSpace: "nowrap",
                overflow: "hidden",
                textOverflow: "ellipsis",
              }}
            >
              {t.label}
            </FocusItem>
          );
        })}
      </Focusable>

      {tab === "parties" && (
        <PartiesPane
          me={state.me}
          activeParty={state.activeParty}
          voice={state.voice}
          openParties={state.openParties}
          pendingInvites={state.pendingInvites}
          friends={state.friends}
          onSetAudioMix={setAudioMix}
          onLeave={leaveParty}
          onRefresh={refresh}
        />
      )}
      {tab === "friends" && (
        <FriendsPane
          friends={state.friends}
          activeParty={state.activeParty}
          onOpenChat={handleOpenFriendChat}
          onRefresh={refresh}
        />
      )}
      {tab === "chats" && (
        <ChatsPane
          me={state.me}
          friends={state.friends}
          avatarCache={state.avatarCache}
          threads={state.threads}
          threadsError={state.threadsError}
          selectedGroupId={selectedGroupId}
          onSelectGroup={setSelectedGroupId}
          onVoiceStarted={() => setTab("parties")}
          jumpLatestSignal={jumpLatestSignal}
          onRefresh={refresh}
        />
      )}
      {tab === "settings" && (
        <SettingsPane
          disconnected={Boolean(state.disconnected)}
          partySoundsEnabled={state.partySoundsEnabled !== false}
          onConnectionChanged={refresh}
          onSignedOut={refresh}
        />
      )}
    </Focusable>
  );
};

class PluginErrorBoundary extends React.Component<
  { children: React.ReactNode },
  { error: string | null }
> {
  constructor(props: { children: React.ReactNode }) {
    super(props);
    this.state = { error: null };
  }
  static getDerivedStateFromError(err: Error) {
    return { error: err?.message || String(err) };
  }
  render() {
    if (this.state.error) {
      return (
        <PanelSection title="PS Chat Error">
          <div style={{ fontSize: "12px", color: "#ff6b6b", padding: "8px", wordBreak: "break-word" }}>
            {this.state.error}
          </div>
          <ButtonItem layout="below" onClick={() => this.setState({ error: null })}>
            Retry
          </ButtonItem>
        </PanelSection>
      );
    }
    return this.props.children;
  }
}

const HeadsetIcon: React.FC = () => (
  <svg
    width="20"
    height="20"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
    style={{ display: "block" }}
  >
    <path d="M3 18v-6a9 9 0 0 1 18 0v6" />
    <path d="M21 19a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3z" />
    <path d="M3 19a2 2 0 0 0 2 2h1a2 2 0 0 0 2-2v-3a2 2 0 0 0-2-2H3z" />
  </svg>
);

export default definePlugin(() => ({
  name: "PS Chat",
  titleView: <div>PS Chat</div>,
  content: (
    <PluginErrorBoundary>
      <Content />
    </PluginErrorBoundary>
  ),
  icon: <HeadsetIcon />,
  onDismantle() {},
}));
