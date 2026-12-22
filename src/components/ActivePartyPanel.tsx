import { ButtonItem, PanelSection, PanelSectionRow, SliderField, ToggleField } from "@decky/ui";
import React from "react";
import { api } from "../api/client";
import type { VoiceState } from "../types";
import { formatMixLabel } from "./voiceHelpers";

interface ActivePartyPanelProps {
  voice: VoiceState;
  onSetParticipantVolume: (accountId: string, pct: number) => void;
  onSetAudioMix: (balance: number) => void;
  onRefresh: () => void;
}

export const ActivePartyPanel: React.FC<ActivePartyPanelProps> = ({
  voice,
  onSetParticipantVolume,
  onSetAudioMix,
  onRefresh,
}) => {
  if (!voice.connected) return null;

  return (
    <PanelSection title="Active Party Voice (L2)">
      <PanelSectionRow>
        <ToggleField
          label="Mute Microphone"
          checked={voice.selfMuted}
          onChange={async (muted) => {
            await api.setVoiceControls({ selfMuted: muted });
            onRefresh();
          }}
        />
      </PanelSectionRow>

      <PanelSectionRow>
        <SliderField
          label={`Game / Voice Mix — ${formatMixLabel(voice.audioMixBalance)}`}
          min={0}
          max={100}
          step={5}
          value={Math.round(voice.audioMixBalance * 100)}
          onChange={(val) => onSetAudioMix(val / 100)}
        />
      </PanelSectionRow>

      <PanelSectionRow>
        <SliderField
          label={`Mic Noise Gate (${Math.round(voice.noiseGateDb)} dB)`}
          min={-70}
          max={-15}
          step={1}
          value={Math.round(voice.noiseGateDb)}
          onChange={async (val) => {
            await api.setVoiceControls({ noiseGateDb: val });
            onRefresh();
          }}
        />
      </PanelSectionRow>

      {voice.participants.map((p) => (
        <PanelSectionRow key={p.accountId}>
          <div style={{ width: "100%" }}>
            <div style={{ fontSize: "12px", fontWeight: 600 }}>
              {p.speaking ? "🟢 " : "⚪ "}
              {p.onlineId} ({p.volumePct}%)
            </div>
            <SliderField
              label="Volume"
              min={0}
              max={200}
              step={5}
              value={p.volumePct}
              onChange={(val) => onSetParticipantVolume(p.accountId, val)}
            />
            <ToggleField
              label={`Local Mute ${p.onlineId}`}
              checked={p.muted}
              onChange={async (muted) => {
                await api.setVoiceControls({ participantId: p.accountId, participantMuted: muted });
                onRefresh();
              }}
            />
          </div>
        </PanelSectionRow>
      ))}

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
  );
};
