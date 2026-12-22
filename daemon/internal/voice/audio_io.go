package voice

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"os/exec"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const (
	opusSampleRate  = 48000
	opusChannels    = 1
	opusFrameSamples = 960 // 20ms at 48kHz
	opusFrameBytes   = opusFrameSamples * 2
)

func startMicCapture(
	ctx context.Context,
	deviceID string,
	env []string,
	mixer *audio.Mixer,
	isMuted func() bool,
	onLevel func(speaking bool, levelPct int),
	track *webrtc.TrackLocalStaticSample,
) {
	enc, err := opus.NewEncoder(
		opus.WithSampleRate(opusSampleRate),
		opus.WithChannels(opusChannels),
		opus.WithBitrate(40000),
		opus.WithApplication(opus.ApplicationVoIP),
	)
	if err != nil {
		return
	}

	args := []string{
		"--format=s16le",
		"--rate=48000",
		"--channels=1",
		"--raw",
		"--latency-msec=20",
		"--stream-name=PS5 Party Mic",
	}
	if deviceID != "" && deviceID != "default" {
		args = append(args, "--device="+deviceID)
	}
	cmd := exec.CommandContext(ctx, "parec", args...)
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	rawBuf := make([]byte, opusFrameBytes)
	pcm := make([]int16, opusFrameSamples)
	gatedBytes := make([]byte, opusFrameBytes)
	opusBuf := make([]byte, 4000)
	lastReport := time.Time{}

	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := io.ReadFull(stdout, rawBuf); err != nil {
			return
		}
		var sumSq float64
		for i := 0; i < opusFrameSamples; i++ {
			s := int16(binary.LittleEndian.Uint16(rawBuf[i*2:]))
			pcm[i] = s
			f := float64(s) / 32768.0
			sumSq += f * f
		}
		muted := isMuted()
		gated, speaking := mixer.ProcessMicFrame(pcm, muted)
		if onLevel != nil && time.Since(lastReport) >= 150*time.Millisecond {
			lastReport = time.Now()
			levelPct := 0
			if !muted {
				rms := math.Sqrt(sumSq / float64(opusFrameSamples))
				levelPct = int(math.Min(100, rms*400))
			}
			onLevel(speaking, levelPct)
		}
		for i := 0; i < opusFrameSamples; i++ {
			binary.LittleEndian.PutUint16(gatedBytes[i*2:], uint16(gated[i]))
		}
		n, err := enc.Encode(gatedBytes, opusBuf)
		if err != nil || n == 0 {
			continue
		}
		_ = track.WriteSample(media.Sample{
			Data:     opusBuf[:n],
			Duration: 20 * time.Millisecond,
		})
	}
}

func startRemotePlayback(
	ctx context.Context,
	deviceID string,
	env []string,
	remoteTrack *webrtc.TrackRemote,
) {
	dec, err := opus.NewDecoderWithOutput(opusSampleRate, opusChannels)
	if err != nil {
		return
	}

	args := []string{
		"--playback",
		"--format=s16le",
		"--rate=48000",
		"--channels=1",
		"--raw",
		"--latency-msec=40",
		"--stream-name=PS5 Party Chat",
	}
	if deviceID != "" && deviceID != "default" {
		args = append(args, "--device="+deviceID)
	}
	cmd := exec.CommandContext(ctx, "pacat", args...)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	pcmOut := make([]int16, 5760) // up to 120ms @ 48kHz
	rawOut := make([]byte, len(pcmOut)*2)

	for {
		if ctx.Err() != nil {
			return
		}
		pkt, _, err := remoteTrack.ReadRTP()
		if err != nil {
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		samples, err := dec.DecodeToInt16(pkt.Payload, pcmOut)
		if err != nil || samples <= 0 {
			continue
		}
		for i := 0; i < samples; i++ {
			binary.LittleEndian.PutUint16(rawOut[i*2:], uint16(pcmOut[i]))
		}
		if _, err := stdin.Write(rawOut[:samples*2]); err != nil {
			return
		}
	}
}
