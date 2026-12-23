import { ButtonItem, Dropdown, PanelSection, PanelSectionRow, ToggleField } from "@decky/ui";
import React, { useEffect, useState } from "react";
import pkg from "../../package.json";
import { api } from "../api/client";
import type { AudioDevice } from "../types";

interface SettingsPaneProps {
  disconnected: boolean;
  partySoundsEnabled: boolean;
  onConnectionChanged: () => void;
  onSignedOut: () => void;
}

export const SettingsPane: React.FC<SettingsPaneProps> = ({
  disconnected,
  partySoundsEnabled: initialPartySoundsEnabled,
  onConnectionChanged,
  onSignedOut,
}) => {
  const [devices, setDevices] = useState<AudioDevice[]>([]);
  const [inputId, setInputId] = useState("default");
  const [outputId, setOutputId] = useState("default");
  const [micAgcLocked, setMicAgcLocked] = useState(true);
  const [partySoundsEnabled, setPartySoundsEnabled] = useState(initialPartySoundsEnabled);
  const [diag, setDiag] = useState<string>("");

  useEffect(() => {
    setPartySoundsEnabled(initialPartySoundsEnabled);
  }, [initialPartySoundsEnabled]);

  useEffect(() => {
    void api.listAudioDevices().then((res) => {
      setDevices(res?.devices ?? []);
    });
  }, []);

  const inputOptions = [
    { data: "default", label: "Follow SteamOS Audio Settings" },
    ...devices
      .filter((d) => d.kind === "input")
      .map((d) => ({
        data: d.id,
        label: d.echoCancel ? `${d.name} (Echo-Cancel)` : d.name,
      })),
  ];

  const outputOptions = [
    { data: "default", label: "Follow SteamOS Audio Settings" },
    ...devices
      .filter((d) => d.kind === "output")
      .map((d) => ({ data: d.id, label: d.name })),
  ];

  return (
    <PanelSection title="Settings">
      <PanelSectionRow>
        <Dropdown
          rgOptions={inputOptions}
          selectedOption={inputId}
          strDefaultLabel="PipeWire Default (Echo-Cancel)"
          onChange={async (opt) => {
            setInputId(opt.data);
            await api.setAudioDevices(opt.data, outputId, micAgcLocked);
          }}
        />
      </PanelSectionRow>

      <PanelSectionRow>
        <Dropdown
          rgOptions={outputOptions}
          selectedOption={outputId}
          strDefaultLabel="PipeWire Default Output"
          onChange={async (opt) => {
            setOutputId(opt.data);
            await api.setAudioDevices(inputId, opt.data, micAgcLocked);
          }}
        />
      </PanelSectionRow>

      <PanelSectionRow>
        <ToggleField
          label="Lock Mic Gain to SteamOS Slider"
          description="Prevents WebRTC AGC from overriding handheld microphone volume."
          checked={micAgcLocked}
          onChange={async (val) => {
            setMicAgcLocked(val);
            await api.setAudioDevices(inputId, outputId, val, partySoundsEnabled);
          }}
        />
      </PanelSectionRow>

      <PanelSectionRow>
        <ToggleField
          label="Party Join/Leave Sounds"
          description="Play an audio chime when you or another member joins or leaves a party."
          checked={partySoundsEnabled}
          onChange={async (val) => {
            setPartySoundsEnabled(val);
            await api.setAudioDevices(inputId, outputId, micAgcLocked, val);
          }}
        />
      </PanelSectionRow>

      <PanelSectionRow>
        <ButtonItem
          layout="below"
          onClick={async () => {
            const out = await api.exportDiagnostics();
            setDiag(JSON.stringify(out));
          }}
        >
          Check Diagnostics
        </ButtonItem>
      </PanelSectionRow>

      {diag && (
        <PanelSectionRow>
          <code style={{ fontSize: "10px", wordBreak: "break-all" }}>{diag}</code>
        </PanelSectionRow>
      )}

      <PanelSectionRow>
        <ButtonItem
          layout="below"
          onClick={async () => {
            if (disconnected) {
              await api.connectPsn();
            } else {
              await api.disconnectPsn();
            }
            onConnectionChanged();
          }}
        >
          {disconnected ? "Connect to PlayStation Network" : "Disconnect (Keep Login)"}
        </ButtonItem>
      </PanelSectionRow>

      <PanelSectionRow>
        <ButtonItem
          layout="below"
          onClick={async () => {
            await api.signOut();
            onSignedOut();
          }}
        >
          Sign Out & Purge Local PSN Tokens
        </ButtonItem>
      </PanelSectionRow>

      <PanelSectionRow>
        <div
          style={{
            width: "100%",
            textAlign: "center",
            fontSize: "10px",
            opacity: 0.5,
            paddingTop: "6px",
            borderTop: "1px solid rgba(255,255,255,0.08)",
          }}
        >
          PS Chat v{pkg.version}
        </div>
      </PanelSectionRow>
    </PanelSection>
  );
};
