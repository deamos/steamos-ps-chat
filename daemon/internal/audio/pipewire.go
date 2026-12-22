package audio

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

type AudioDevice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // "input" or "output"
	EchoCancel  bool   `json:"echoCancel"`
	IsDefault   bool   `json:"isDefault"`
}

type AudioBridge interface {
	ListDevices(ctx context.Context) ([]AudioDevice, error)
	SetInputDevice(id string) error
	SetOutputDevice(id string) error
	SetGameVoiceMix(balance float64) error
	SetMicAGCLock(locked bool) error
}

type CommandRunner func(ctx context.Context, name string, args ...string) (string, error)

type PipeWireBridge struct {
	mu           sync.Mutex
	run          CommandRunner
	inputID      string
	outputID     string
	balance      float64
	micAGCLocked bool
}

func detectPulseEnv() []string {
	env := os.Environ()
	if os.Getenv("PULSE_SERVER") != "" && os.Getenv("XDG_RUNTIME_DIR") != "" {
		return env
	}
	// Decky Loader runs as root on SteamOS while PipeWire runs under the deck user (/run/user/1000).
	candidates := []string{"/run/user/1000"}
	if matches, err := filepath.Glob("/run/user/*"); err == nil {
		candidates = append(candidates, matches...)
	}
	for _, dir := range candidates {
		sock := filepath.Join(dir, "pulse", "native")
		if _, err := os.Stat(sock); err == nil {
			env = append(env, "XDG_RUNTIME_DIR="+dir, "PULSE_SERVER=unix:"+sock)
			return env
		}
	}
	return env
}

func NewPipeWireBridge(runner CommandRunner) *PipeWireBridge {
	if runner == nil {
		runner = func(ctx context.Context, name string, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Env = detectPulseEnv()
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
	}
	return &PipeWireBridge{
		run:     runner,
		balance: 0.5,
	}
}

func (p *PipeWireBridge) ListDevices(ctx context.Context) ([]AudioDevice, error) {
	var devices []AudioDevice

	if out, err := p.run(ctx, "pactl", "list", "short", "sources"); err == nil {
		for _, d := range parsePactlShort(out, "input") {
			if !strings.HasSuffix(d.ID, ".monitor") {
				devices = append(devices, d)
			}
		}
	}
	if out, err := p.run(ctx, "pactl", "list", "short", "sinks"); err == nil {
		devices = append(devices, parsePactlShort(out, "output")...)
	}
	return devices, nil
}

func parsePactlShort(raw, kind string) []AudioDevice {
	var out []AudioDevice
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		id := fields[1]
		isEC := strings.Contains(strings.ToLower(id), "echo-cancel")
		out = append(out, AudioDevice{
			ID:         id,
			Name:       id,
			Kind:       kind,
			EchoCancel: isEC,
		})
	}
	return out
}

// PreferredInputDevice prefers SteamOS's built-in PipeWire echo-cancel-source
// so built-in Steam Deck speakers + mic work cleanly without bundling C++ AEC.
func (p *PipeWireBridge) PreferredInputDevice(devices []AudioDevice) AudioDevice {
	var fallback AudioDevice
	for _, d := range devices {
		if d.Kind != "input" {
			continue
		}
		if d.EchoCancel {
			return d
		}
		if fallback.ID == "" {
			fallback = d
		}
	}
	return fallback
}

func (p *PipeWireBridge) SetInputDevice(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inputID = id
	return nil
}

func (p *PipeWireBridge) SetOutputDevice(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.outputID = id
	return nil
}

func (p *PipeWireBridge) SetGameVoiceMix(balance float64) error {
	if balance < 0 {
		balance = 0
	}
	if balance > 1 {
		balance = 1
	}
	p.mu.Lock()
	p.balance = balance
	p.mu.Unlock()

	// Scale PipeWire sink-inputs: voice gain = min(1, balance*2), game gain = min(1, (1-balance)*2).
	voiceVol := 100
	gameVol := 100
	if balance < 0.5 {
		voiceVol = int(balance * 200)
	} else if balance > 0.5 {
		gameVol = int((1.0 - balance) * 200)
	}
	out, err := p.run(context.Background(), "pactl", "list", "short", "sink-inputs")
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		sinkInputID := fields[0]
		targetVol := gameVol
		if strings.Contains(strings.ToLower(line), "ps5 party chat") {
			targetVol = voiceVol
		}
		_, _ = p.run(context.Background(), "pactl", "set-sink-input-volume", sinkInputID, fmt.Sprintf("%d%%", targetVol))
	}
	return nil
}

func (p *PipeWireBridge) SetMicAGCLock(locked bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.micAGCLocked = locked
	return nil
}

func (p *PipeWireBridge) SelectedInput() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inputID
}

func (p *PipeWireBridge) SelectedOutput() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.outputID
}

func (p *PipeWireBridge) PulseEnv() []string {
	return detectPulseEnv()
}
