import { ButtonItem, PanelSection, PanelSectionRow, TextField } from "@decky/ui";
import QRCode from "qrcode";
import React, { useState } from "react";
import { api } from "../api/client";
import type { QRSessionInfo } from "../types";

interface AuthViewProps {
  settingsFilePath?: string;
  onAuthenticated: () => void;
}

export const AuthView: React.FC<AuthViewProps> = ({ settingsFilePath, onAuthenticated }) => {
  const [qr, setQr] = useState<QRSessionInfo | null>(null);
  const [qrDataUrl, setQrDataUrl] = useState<string>("");
  const [npsso, setNpsso] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const handleStartQr = async () => {
    setError("");
    try {
      const info = await api.startQrLogin();
      setQr(info);
      const dataUrl = await QRCode.toDataURL(info.url, {
        width: 220,
        margin: 2,
        color: { dark: "#000000", light: "#ffffff" },
      });
      setQrDataUrl(dataUrl);
    } catch {
      setError("Failed to start LAN QR login session.");
    }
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
          {qr ? "Refresh Phone Login QR Code" : "Show Phone Login QR Code"}
        </ButtonItem>
      </PanelSectionRow>

      {qr && qrDataUrl && (
        <PanelSectionRow>
          <div
            style={{
              display: "flex",
              flexDirection: "column",
              alignItems: "center",
              gap: "6px",
              width: "100%",
              padding: "6px 0",
            }}
          >
            <img
              src={qrDataUrl}
              alt="Scan with phone to sign in"
              style={{ width: "180px", height: "180px", borderRadius: "8px", background: "#fff" }}
            />
            <div style={{ fontSize: "11px", opacity: 0.8, textAlign: "center" }}>
              Scan on your phone (same Wi-Fi) or open:
              <br />
              <code style={{ wordBreak: "break-all" }}>{qr.url}</code>
            </div>
          </div>
        </PanelSectionRow>
      )}

      {settingsFilePath && (
        <PanelSectionRow>
          <div style={{ fontSize: "11px", opacity: 0.85, width: "100%" }}>
            Or edit <code>{settingsFilePath}</code> and set <code>{"{\"npsso\": \"...\"}"}</code>:
          </div>
        </PanelSectionRow>
      )}
      {settingsFilePath && (
        <PanelSectionRow>
          <ButtonItem layout="below" onClick={onAuthenticated}>
            Load NPSSO from settings.json
          </ButtonItem>
        </PanelSectionRow>
      )}

      <PanelSectionRow>
        <TextField
          label="Manual NPSSO Paste"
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
