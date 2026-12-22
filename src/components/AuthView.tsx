import { ButtonItem, PanelSection, PanelSectionRow, TextField } from "@decky/ui";
import React, { useState } from "react";
import { api } from "../api/client";
import type { QRSessionInfo } from "../types";

interface AuthViewProps {
  onAuthenticated: () => void;
}

export const AuthView: React.FC<AuthViewProps> = ({ onAuthenticated }) => {
  const [qr, setQr] = useState<QRSessionInfo | null>(null);
  const [npsso, setNpsso] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const handleStartQr = async () => {
    setError("");
    const info = await api.startQrLogin();
    setQr(info);
  };

  const handleSubmitNpsso = async () => {
    if (!npsso.trim()) return;
    setBusy(true);
    setError("");
    try {
      const res = await api.submitNpsso(npsso.trim());
      if (res.authenticated) {
        setNpsso("");
        onAuthenticated();
      } else {
        setError(res.error ?? "PSN authentication failed");
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <PanelSection title="Sign in to PlayStation Network">
      <PanelSectionRow>
        <div
          style={{
            background: "rgba(245,166,35,0.14)",
            border: "1px solid #f5a623",
            borderRadius: "6px",
            padding: "8px",
            fontSize: "12px",
          }}
        >
          <strong>Unofficial PSN Notice:</strong> Uses reverse-engineered PlayStation App
          endpoints. Testing on a secondary/burner PSN account is strongly recommended.
        </div>
      </PanelSectionRow>

      <PanelSectionRow>
        <ButtonItem layout="below" onClick={handleStartQr}>
          Start Phone / LAN Companion Login
        </ButtonItem>
      </PanelSectionRow>

      {qr && (
        <PanelSectionRow>
          <div style={{ fontSize: "12px", padding: "6px 0" }}>
            Open on your phone (same Wi-Fi): <code>{qr.url}</code>
          </div>
        </PanelSectionRow>
      )}

      <PanelSectionRow>
        <TextField
          label="Manual NPSSO Fallback"
          value={npsso}
          onChange={(e) => setNpsso(e.target.value)}
        />
      </PanelSectionRow>
      <PanelSectionRow>
        <ButtonItem layout="below" disabled={busy || !npsso.trim()} onClick={handleSubmitNpsso}>
          {busy ? "Signing in..." : "Sign In with NPSSO"}
        </ButtonItem>
      </PanelSectionRow>

      {error && (
        <PanelSectionRow>
          <div style={{ color: "#ff6b6b", fontSize: "12px" }}>{error}</div>
        </PanelSectionRow>
      )}
    </PanelSection>
  );
};
