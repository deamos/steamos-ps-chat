package psn_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
)

func TestEventStreamFallsBackToPollingOnSocketDrop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	es := psn.NewEventStream(psn.EventStreamConfig{
		PollInterval: 15 * time.Millisecond,
		DialFunc: func(ctx context.Context) (<-chan psn.PushEvent, error) {
			return nil, errors.New("socket unavailable")
		},
		PollFunc: func(ctx context.Context) ([]psn.PushEvent, error) {
			return []psn.PushEvent{
				{Type: "message", GroupID: "grp-1", Summary: "poll update"},
			}, nil
		},
	})

	ch, err := es.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	select {
	case ev := <-ch:
		if ev.Type != "message" || ev.GroupID != "grp-1" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for fallback poll event")
	}
}
