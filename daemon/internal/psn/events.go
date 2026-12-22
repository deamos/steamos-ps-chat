package psn

import (
	"context"
	"time"
)

type EventStreamConfig struct {
	PollInterval time.Duration
	DialFunc     func(ctx context.Context) (<-chan PushEvent, error)
	PollFunc     func(ctx context.Context) ([]PushEvent, error)
}

type EventStream struct {
	cfg EventStreamConfig
}

func NewEventStream(cfg EventStreamConfig) *EventStream {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 10 * time.Second
	}
	return &EventStream{cfg: cfg}
}

func (e *EventStream) Subscribe(ctx context.Context) (<-chan PushEvent, error) {
	out := make(chan PushEvent, 32)
	go e.run(ctx, out)
	return out, nil
}

func (e *EventStream) run(ctx context.Context, out chan<- PushEvent) {
	defer close(out)

	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}

		if e.cfg.DialFunc != nil {
			wsCh, err := e.cfg.DialFunc(ctx)
			if err == nil && wsCh != nil {
				backoff = 2 * time.Second
				if !e.pumpSocket(ctx, wsCh, out) {
					return
				}
			}
		}

		// Fallback poll while socket is disconnected.
		if e.cfg.PollFunc != nil {
			if events, err := e.cfg.PollFunc(ctx); err == nil {
				for _, ev := range events {
					select {
					case out <- ev:
					case <-ctx.Done():
						return
					}
				}
			}
		}

		wait := e.cfg.PollInterval
		if backoff < wait {
			wait = backoff
		}
		if err := sleepContext(ctx, wait); err != nil {
			return
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (e *EventStream) pumpSocket(ctx context.Context, wsCh <-chan PushEvent, out chan<- PushEvent) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case ev, ok := <-wsCh:
			if !ok {
				return true
			}
			select {
			case out <- ev:
			case <-ctx.Done():
				return false
			}
		}
	}
}
