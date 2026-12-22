package voice_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
)

func TestVoiceEngineHandlesSuspendResumeClockJump(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	eng := voice.NewEngine(voice.EngineConfig{
		NowFunc:            clock,
		HeartbeatInterval:  15 * time.Millisecond,
		SuspendJumpThresh:  15 * time.Second,
		Signaler:           voice.NewStubSignaler(),
	})
	defer eng.Close()

	if err := eng.Join(context.Background(), "party-1"); err != nil {
		t.Fatalf("Join: %v", err)
	}

	// Simulate Steam Deck sleep/resume wall-clock jump (>15s)
	mu.Lock()
	now = now.Add(30 * time.Second)
	mu.Unlock()

	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case ev := <-eng.Events():
			if ev.Type == "rejoin_available" && ev.PartyID == "party-1" {
				if eng.State().Connected {
					t.Fatal("expected Connected=false after suspend disconnect")
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for rejoin_available event after suspend clock jump")
		}
	}
}
