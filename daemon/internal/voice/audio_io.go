package voice

import (
	"context"
	"encoding/binary"
	"io"
	"log"
	"math"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const (
	opusSampleRate   = 48000
	opusChannels     = 1
	opusFrameSamples = 960 // 20ms at 48kHz
	opusFrameBytes   = opusFrameSamples * 2
)

type audioStats struct {
	micTx       atomic.Int64
	rtpRx       atomic.Int64
	remoteTrks  atomic.Int64
	micErr      atomic.Value // string
	spkErr      atomic.Value // string
}

func (a *audioStats) setMicErr(s string) { a.micErr.Store(s) }
func (a *audioStats) setSpkErr(s string) { a.spkErr.Store(s) }
func (a *audioStats) getMicErr() string {
	if v, ok := a.micErr.Load().(string); ok {
		return v
	}
	return ""
}
func (a *audioStats) getSpkErr() string {
	if v, ok := a.spkErr.Load().(string); ok {
		return v
	}
	return ""
}

func startMicCapture(
	ctx context.Context,
	deviceID string,
	env []string,
	mixer *audio.Mixer,
	isMuted func() bool,
	onLevel func(speaking bool, levelPct int),
	track *webrtc.TrackLocalStaticSample,
	stats *audioStats,
) {
	enc, err := opus.NewEncoder(
		opus.WithSampleRate(opusSampleRate),
		opus.WithChannels(opusChannels),
		opus.WithBitrate(40000),
		opus.WithApplication(opus.ApplicationAudio),
		opus.WithBandwidth(opus.BandwidthWideband),
	)
	if err != nil {
		if stats != nil {
			stats.setMicErr("enc:" + err.Error())
		}
		return
	}

	args := []string{
		"--format=s16le",
		"--rate=48000",
		"--channels=1",
		"--raw",
		"--latency-msec=20",
		"--stream-name=PS Party Mic",
	}
	if deviceID != "" && deviceID != "default" {
		args = append(args, "--device="+deviceID)
	}
	cmd := exec.CommandContext(ctx, "parec", args...)
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if stats != nil {
			stats.setMicErr("pipe:" + err.Error())
		}
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("[voice] parec start failed: %v", err)
		if stats != nil {
			stats.setMicErr("parec:" + err.Error())
		}
		return
	}
	log.Printf("[voice] parec started (device=%q)", deviceID)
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
			if stats != nil && ctx.Err() == nil {
				stats.setMicErr("read:" + err.Error())
			}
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
		if err := track.WriteSample(media.Sample{
			Data:     opusBuf[:n],
			Duration: 20 * time.Millisecond,
		}); err == nil && stats != nil {
			stats.micTx.Add(1)
		}
	}
}

func startRemotePlayback(
	ctx context.Context,
	deviceID string,
	env []string,
	remoteTrack *webrtc.TrackRemote,
	stats *audioStats,
	onSpeaking func(speaking bool),
) {
	if stats != nil {
		stats.remoteTrks.Add(1)
	}
	if onSpeaking != nil {
		defer onSpeaking(false)
	}
	dec, err := opus.NewDecoderWithOutput(opusSampleRate, opusChannels)
	if err != nil {
		if stats != nil {
			stats.setSpkErr("dec:" + err.Error())
		}
		return
	}

	args := []string{
		"--playback",
		"--format=s16le",
		"--rate=48000",
		"--channels=1",
		"--raw",
		"--latency-msec=40",
		"--stream-name=PS Party Chat",
	}
	if deviceID != "" && deviceID != "default" {
		args = append(args, "--device="+deviceID)
	}
	cmd := exec.CommandContext(ctx, "pacat", args...)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		if stats != nil {
			stats.setSpkErr("pipe:" + err.Error())
		}
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("[voice] pacat start failed: %v", err)
		if stats != nil {
			stats.setSpkErr("pacat:" + err.Error())
		}
		return
	}
	log.Printf("[voice] pacat started (device=%q ssrc=%d)", deviceID, remoteTrack.SSRC())
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	pcmOut := make([]int16, 5760) // up to 120ms @ 48kHz
	rawOut := make([]byte, len(pcmOut)*2)
	loggedFirst := false
	var lastVoice time.Time
	currentlySpeaking := false

	for {
		if ctx.Err() != nil {
			return
		}
		pkt, _, err := remoteTrack.ReadRTP()
		if err != nil {
			log.Printf("[voice] remote ReadRTP ended (ssrc=%d): %v", remoteTrack.SSRC(), err)
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		if stats != nil {
			stats.rtpRx.Add(1)
		}
		samples, err := dec.DecodeToInt16(pkt.Payload, pcmOut)
		if err != nil || samples <= 0 {
			if !loggedFirst {
				log.Printf("[voice] opus decode err (pt=%d len=%d): %v", pkt.PayloadType, len(pkt.Payload), err)
				loggedFirst = true
			}
			continue
		}
		if !loggedFirst {
			log.Printf("[voice] remote audio playing! pt=%d payloadLen=%d samples=%d", pkt.PayloadType, len(pkt.Payload), samples)
			loggedFirst = true
		}
		var sumSq float64
		for i := 0; i < samples; i++ {
			s := pcmOut[i]
			binary.LittleEndian.PutUint16(rawOut[i*2:], uint16(s))
			f := float64(s) / 32768.0
			sumSq += f * f
		}
		if onSpeaking != nil {
			rms := math.Sqrt(sumSq / float64(samples))
			if rms > 0.015 {
				lastVoice = time.Now()
			}
			nowSpeaking := !lastVoice.IsZero() && time.Since(lastVoice) < 350*time.Millisecond
			if nowSpeaking != currentlySpeaking {
				currentlySpeaking = nowSpeaking
				onSpeaking(nowSpeaking)
			}
		}
		if _, err := stdin.Write(rawOut[:samples*2]); err != nil {
			if stats != nil && ctx.Err() == nil {
				stats.setSpkErr("write:" + err.Error())
			}
			return
		}
	}
}
