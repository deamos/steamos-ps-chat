import { describe, expect, it } from "vitest";
import {
  applyPsnEvent,
  clampAudioMix,
  clampParticipantVolume,
  createInitialState,
} from "../state/psnReducer";
import { formatMixLabel } from "../components/voiceHelpers";

describe("Voice controls and rejoin state", () => {
  it("clampsPerUserVolumeBetween0And200AndMixBetween0And1", () => {
    expect(clampParticipantVolume(-25)).toBe(0);
    expect(clampParticipantVolume(135.4)).toBe(135);
    expect(clampParticipantVolume(999)).toBe(200);

    expect(clampAudioMix(-0.5)).toBe(0);
    expect(clampAudioMix(0.5)).toBe(0.5);
    expect(clampAudioMix(2.5)).toBe(1);
    expect(formatMixLabel(0.5)).toBe("Balanced (50/50)");
  });

  it("surfacesRejoinPromptOnSuspendResumeEvent", () => {
    const start = createInitialState();
    start.voice.connected = true;
    start.voice.partyId = "party-99";

    const afterSuspend = applyPsnEvent(start, {
      type: "rejoin_available",
      partyId: "party-99",
    });
    expect(afterSuspend.voice.connected).toBe(false);
    expect(afterSuspend.voice.rejoinPartyId).toBe("party-99");

    const afterRejoin = applyPsnEvent(afterSuspend, {
      type: "voice_connected",
      partyId: "party-99",
      voice: {
        ...afterSuspend.voice,
        connected: true,
        partyId: "party-99",
        rejoinPartyId: "",
      },
    });
    expect(afterRejoin.voice.connected).toBe(true);
    expect(afterRejoin.voice.rejoinPartyId).toBe("");
  });
});
