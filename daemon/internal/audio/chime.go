package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os/exec"
	"time"
)

type ChimeKind string

const (
	ChimeJoin  ChimeKind = "join"
	ChimeLeave ChimeKind = "leave"
)

const chimeSampleRate = 48000

// GenerateChimePCM synthesizes a short, soft two-tone 48kHz mono s16le PCM chime.
// Join plays an ascending C5 -> E5 chime; Leave plays a descending E5 -> C5 chime.
func GenerateChimePCM(kind ChimeKind) []byte {
	var freqs [2]float64
	switch kind {
	case ChimeLeave:
		freqs = [2]float64{659.25, 523.25} // E5 -> C5
	default:
		freqs = [2]float64{523.25, 659.25} // C5 -> E5
	}

	const (
		noteSamples = chimeSampleRate * 110 / 1000 // 110ms per note
		gapSamples  = chimeSampleRate * 20 / 1000  // 20ms gap
		fadeSamples = chimeSampleRate * 18 / 1000  // 18ms smooth attack/release
		amplitude   = 0.22 * 32767.0
	)
	totalSamples := noteSamples*2 + gapSamples
	out := make([]byte, totalSamples*2)

	writeNote := func(offset int, freq float64) {
		for i := 0; i < noteSamples; i++ {
			env := 1.0
			if i < fadeSamples {
				env = float64(i) / float64(fadeSamples)
			} else if i > noteSamples-fadeSamples {
				env = float64(noteSamples-i) / float64(fadeSamples)
			}
			val := math.Sin(2*math.Pi*freq*float64(i)/float64(chimeSampleRate)) * amplitude * env
			sample := int16(val)
			binary.LittleEndian.PutUint16(out[(offset+i)*2:], uint16(sample))
		}
	}

	writeNote(0, freqs[0])
	writeNote(noteSamples+gapSamples, freqs[1])
	return out
}

// PlayChime plays a non-blocking join/leave chime through PipeWire/PulseAudio (pacat).
func PlayChime(ctx context.Context, deviceID string, env []string, kind ChimeKind) {
	pcm := GenerateChimePCM(kind)
	go func() {
		playCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		args := []string{
			"--playback",
			"--format=s16le",
			"--rate=48000",
			"--channels=1",
			"--raw",
			"--stream-name=PS Party Chime",
		}
		if deviceID != "" && deviceID != "default" {
			args = append(args, "--device="+deviceID)
		}
		cmd := exec.CommandContext(playCtx, "pacat", args...)
		cmd.Env = env
		cmd.Stdin = bytes.NewReader(pcm)
		_ = cmd.Run()
	}()
}

// PlayChime plays a party join/leave sound on the selected PipeWire output device.
func (p *PipeWireBridge) PlayChime(kind ChimeKind) {
	if p == nil {
		return
	}
	PlayChime(context.Background(), p.SelectedOutput(), p.PulseEnv(), kind)
}
