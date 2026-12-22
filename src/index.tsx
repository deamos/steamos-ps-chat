import { definePlugin } from "@decky/api";
import { ButtonItem, Focusable, PanelSection } from "@decky/ui";
import React, { useState } from "react";
import { ActivePartyPanel } from "./components/ActivePartyPanel";
import { ActiveVoiceBanner } from "./components/ActiveVoiceBanner";
import { AuthView } from "./components/AuthView";
import { ChatsPane } from "./components/ChatsPane";
import { FriendsPane } from "./components/FriendsPane";
import { FocusItem } from "./components/FocusItem";
import { HeaderBar } from "./components/HeaderBar";
import { PartiesPane } from "./components/PartiesPane";
import { SettingsPane } from "./components/SettingsPane";
import { usePsnStore } from "./state/usePsnStore";
import type { MainTab } from "./types";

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
    setParticipantVolume,
    setAudioMix,
    rejoinParty,
  } = usePsnStore();
  const [tab, setTabState] = useState<MainTab>(() => cachedTab);
  const [jumpLatestSignal, setJumpLatestSignal] = useState(0);

  const setTab = (next: MainTab) => {
    cachedTab = next;
    setTabState(next);
  };

  const cycleTab = (delta: number) => {
    const idx = TABS.findIndex((t) => t.id === tab);
    setTab(TABS[(idx + delta + TABS.length) % TABS.length].id);
  };

  if (loading) {
    return (
      <PanelSection title="PS5 Chat">
        <div style={{ fontSize: "12px", padding: "8px" }}>Connecting to PS5 Chat daemon...</div>
      </PanelSection>
    );
  }

  if (!state.authenticated) {
    return <AuthView settingsFilePath={state.settingsFilePath} onAuthenticated={refresh} />;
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

      <ActiveVoiceBanner voice={state.voice} onRejoin={rejoinParty} onRefresh={refresh} />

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
        <>
          <PartiesPane
            me={state.me}
            activeParty={state.activeParty}
            voice={state.voice}
            openParties={state.openParties}
            pendingInvites={state.pendingInvites}
            friends={state.friends}
            onSetAudioMix={setAudioMix}
            onRefresh={refresh}
          />
          <ActivePartyPanel
            voice={state.voice}
            onSetParticipantVolume={setParticipantVolume}
            onSetAudioMix={setAudioMix}
            onRefresh={refresh}
          />
        </>
      )}
      {tab === "friends" && (
        <FriendsPane
          friends={state.friends}
          onOpenChat={() => setTab("chats")}
          onRefresh={refresh}
        />
      )}
      {tab === "chats" && (
        <ChatsPane
          me={state.me}
          friends={state.friends}
          threads={state.threads}
          jumpLatestSignal={jumpLatestSignal}
          onRefresh={refresh}
        />
      )}
      {tab === "settings" && <SettingsPane onSignedOut={refresh} />}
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
        <PanelSection title="PS5 Chat Error">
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

export default definePlugin(() => ({
  name: "PS5 Chat",
  titleView: <div>PS5 Chat</div>,
  content: (
    <PluginErrorBoundary>
      <Content />
    </PluginErrorBoundary>
  ),
  icon: <span>PS5</span>,
  onDismantle() {},
}));
