package audio

import (
	"math"
	"sync"
)

type Mixer struct {
	mu           sync.RWMutex
	volumes      map[string]int
	muted        map[string]bool
	noiseGateDB  float64
	audioBalance float64 // 0.0 = all game, 0.5 = balanced, 1.0 = all voice
}

func NewMixer() *Mixer {
	return &Mixer{
		volumes:      make(map[string]int),
		muted:        make(map[string]bool),
		noiseGateDB:  -45.0,
		audioBalance: 0.5,
	}
}

func (m *Mixer) SetParticipantVolume(accountID string, pct int) {
	if pct < 0 {
		pct = 0
	}
	if pct > 200 {
		pct = 200
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.volumes[accountID] = pct
}

func (m *Mixer) SetParticipantMute(accountID string, muted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.muted[accountID] = muted
}

func (m *Mixer) SetNoiseGate(db float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noiseGateDB = db
}

func (m *Mixer) NoiseGate() float64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.noiseGateDB
}

func (m *Mixer) MixFrames(frames map[string][]int16) []int16 {
	m.mu.RLock()
	defer m.mu.RUnlock()

	maxLen := 0
	for _, f := range frames {
		if len(f) > maxLen {
			maxLen = len(f)
		}
	}
	if maxLen == 0 {
		return nil
	}

	acc := make([]int32, maxLen)
	for id, samples := range frames {
		if m.muted[id] {
			continue
		}
		vol, ok := m.volumes[id]
		if !ok {
			vol = 100
		}
		if vol == 0 {
			continue
		}
		for i, s := range samples {
			acc[i] += int32(float64(s) * float64(vol) / 100.0)
		}
	}

	out := make([]int16, maxLen)
	for i, v := range acc {
		if v > math.MaxInt16 {
			out[i] = math.MaxInt16
		} else if v < math.MinInt16 {
			out[i] = math.MinInt16
		} else {
			out[i] = int16(v)
		}
	}
	return out
}

func (m *Mixer) ProcessMicFrame(samples []int16, selfMuted bool) ([]int16, bool) {
	out := make([]int16, len(samples))
	if selfMuted || len(samples) == 0 {
		return out, false
	}

	m.mu.RLock()
	gateDB := m.noiseGateDB
	m.mu.RUnlock()

	var sumSq float64
	for _, s := range samples {
		f := float64(s) / float64(math.MaxInt16)
		sumSq += f * f
	}
	rms := math.Sqrt(sumSq / float64(len(samples)))
	db := -120.0
	if rms > 0 {
		db = 20 * math.Log10(rms)
	}
	if db < gateDB {
		return out, false
	}
	copy(out, samples)
	return out, true
}
