import { ButtonItem, Dropdown, PanelSection, PanelSectionRow, ToggleField } from "@decky/ui";
import React, { useEffect, useState } from "react";
import { api } from "../api/client";
import type { AudioDevice } from "../types";

interface SettingsPaneProps {
  onSignedOut: () => void;
}

export const SettingsPane: React.FC<SettingsPaneProps> = ({ onSignedOut }) => {
  const [devices, setDevices] = useState<AudioDevice[]>([]);
  const [inputId, setInputId] = useState("");
  const [outputId, setOutputId] = useState("");
  const [micAgcLocked, setMicAgcLocked] = useState(true);
  const [diag, setDiag] = useState<string>("");

  useEffect(() => {
    void api.listAudioDevices().then((res) => {
      const list = res?.devices ?? [];
      setDevices(list);
      const preferredIn =
        list.find((d) => d.kind === "input" && d.echoCancel) ??
        list.find((d) => d.kind === "input");
      const preferredOut = list.find((d) => d.kind === "output");
      if (preferredIn) setInputId(preferredIn.id);
      if (preferredOut) setOutputId(preferredOut.id);
    });
  }, []);

  const inputOptions =
    devices.filter((d) => d.kind === "input").length > 0
      ? devices
          .filter((d) => d.kind === "input")
          .map((d) => ({
            data: d.id,
            label: d.echoCancel ? `${d.name} (Echo-Cancel)` : d.name,
          }))
      : [{ data: "default", label: "PipeWire Default Input" }];

  const outputOptions =
    devices.filter((d) => d.kind === "output").length > 0
      ? devices
          .filter((d) => d.kind === "output")
          .map((d) => ({ data: d.id, label: d.name }))
      : [{ data: "default", label: "PipeWire Default Output" }];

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
            await api.setAudioDevices(inputId, outputId, val);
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
            await api.signOut();
            onSignedOut();
          }}
        >
          Sign Out & Purge Local PSN Tokens
        </ButtonItem>
      </PanelSectionRow>
    </PanelSection>
  );
};
