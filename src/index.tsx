import { definePlugin } from "@decky/api";
import { ButtonItem, Focusable, PanelSection } from "@decky/ui";
import React, { useState } from "react";
import { ActivePartyPanel } from "./components/ActivePartyPanel";
import { ActiveVoiceBanner } from "./components/ActiveVoiceBanner";
import { AuthView } from "./components/AuthView";
import { ChatsPane } from "./components/ChatsPane";
import { FriendsPane } from "./components/FriendsPane";
import { HeaderBar } from "./components/HeaderBar";
import { PartiesPane } from "./components/PartiesPane";
import { SettingsPane } from "./components/SettingsPane";
import { usePsnStore } from "./state/usePsnStore";
import type { MainTab } from "./types";

const TABS: MainTab[] = ["parties", "friends", "chats", "settings"];

const Content: React.FC = () => {
  const {
    state,
    loading,
    refresh,
    setOnlineStatus,
    setParticipantVolume,
    setAudioMix,
    rejoinParty,
  } = usePsnStore();
  const [tab, setTab] = useState<MainTab>("parties");
  const [jumpLatestSignal, setJumpLatestSignal] = useState(0);

  const cycleTab = (delta: number) => {
    const idx = TABS.indexOf(tab);
    setTab(TABS[(idx + delta + TABS.length) % TABS.length]);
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
      style={{ display: "flex", flexDirection: "column", gap: "6px" }}
    >
      <HeaderBar
        onlineStatus={state.onlineStatus}
        presenceWriteDegraded={state.presenceWriteDegraded}
        voice={state.voice}
        onChangeStatus={setOnlineStatus}
        onFocusVoice={() => setTab("parties")}
      />

      <ActiveVoiceBanner voice={state.voice} onRejoin={rejoinParty} onRefresh={refresh} />

      <Focusable style={{ display: "flex", gap: "4px", padding: "0 6px" }}>
        {TABS.map((t) => (
          <ButtonItem key={t} layout="inline" onClick={() => setTab(t)}>
            {t.toUpperCase()}
          </ButtonItem>
        ))}
      </Focusable>

      {tab === "parties" && (
        <>
          <ActivePartyPanel
            voice={state.voice}
            onSetParticipantVolume={setParticipantVolume}
            onSetAudioMix={setAudioMix}
            onRefresh={refresh}
          />
          <PartiesPane
            openParties={state.openParties}
            pendingInvites={state.pendingInvites}
            friends={state.friends}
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
          threads={state.threads}
          jumpLatestSignal={jumpLatestSignal}
          onRefresh={refresh}
        />
      )}
      {tab === "settings" && <SettingsPane onSignedOut={refresh} />}
    </Focusable>
  );
};

export default definePlugin(() => ({
  name: "PS5 Chat",
  titleView: <div>PS5 Chat</div>,
  content: <Content />,
  icon: <span>PS5</span>,
  onDismantle() {},
}));
