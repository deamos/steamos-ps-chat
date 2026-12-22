package audio_test

import (
	"context"
	"testing"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
)

func TestMixerPerUserGainAndNoiseGate(t *testing.T) {
	m := audio.NewMixer()
	m.SetParticipantVolume("u1", 150)
	m.SetParticipantVolume("u2", 100)
	m.SetParticipantMute("u2", true)

	// Mix two streams: u1 at 150% (10000 -> 15000), u2 muted (ignored)
	out := m.MixFrames(map[string][]int16{
		"u1": {10000, 25000},
		"u2": {12000, 12000},
	})
	if len(out) != 2 {
		t.Fatalf("len(out) = %d, want 2", len(out))
	}
	if out[0] != 15000 {
		t.Fatalf("out[0] = %d, want 15000", out[0])
	}
	if out[1] != 32767 {
		t.Fatalf("out[1] = %d, want 32767 (clamped)", out[1])
	}

	// Noise gate attenuates quiet mic frames below threshold
	m.SetNoiseGate(-30.0)
	quiet := []int16{10, -10, 8, -8}
	gated, speaking := m.ProcessMicFrame(quiet, false)
	if speaking {
		t.Fatal("expected quiet frame not to trigger speaking")
	}
	for _, s := range gated {
		if s != 0 {
			t.Fatalf("expected quiet sample gated to 0, got %d", s)
		}
	}

	loud := []int16{12000, -12000, 11000, -11000}
	_, speakingLoud := m.ProcessMicFrame(loud, false)
	if !speakingLoud {
		t.Fatal("expected loud frame to trigger speaking")
	}
}

func TestPipeWireDeviceSelectionPrefersEchoCancelSource(t *testing.T) {
	fakePactlOut := `
1	alsa_input.pci-0000_04_00.5-platform-acp5x_mach.0.HiFi__hw_acp5x_0__source	PipeWire	s16le 2ch 48000Hz	IDLE
2	echo-cancel-source	PipeWire	float32le 1ch 48000Hz	RUNNING
`
	runner := func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "pactl" && len(args) >= 3 && args[2] == "sources" {
			return fakePactlOut, nil
		}
		return "", nil
	}

	pw := audio.NewPipeWireBridge(runner)
	devices, err := pw.ListDevices(context.Background())
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	def := pw.PreferredInputDevice(devices)
	if def.ID != "echo-cancel-source" {
		t.Fatalf("PreferredInputDevice = %+v, want echo-cancel-source", def)
	}
}

func TestPipeWireSetGameVoiceMixAppliesSinkInputVolumes(t *testing.T) {
	var calls [][]string
	runner := func(ctx context.Context, name string, args ...string) (string, error) {
		calls = append(calls, append([]string{name}, args...))
		if name == "pactl" && len(args) >= 3 && args[2] == "sink-inputs" {
			return "42\t0\t12\tprotocol-native.c\tfloat32le 2ch 48000Hz\n99\t0\t15\tPS5 Party Chat\tfloat32le 2ch 48000Hz\n", nil
		}
		return "", nil
	}
	pw := audio.NewPipeWireBridge(runner)
	if err := pw.SetGameVoiceMix(0.75); err != nil {
		t.Fatalf("SetGameVoiceMix: %v", err)
	}
	foundSet := false
	for _, c := range calls {
		if len(c) >= 4 && c[0] == "pactl" && c[1] == "set-sink-input-volume" {
			foundSet = true
		}
	}
	if !foundSet {
		t.Fatalf("expected pactl set-sink-input-volume call, got %v", calls)
	}
}
