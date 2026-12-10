package main

import (
	"context"
	"testing"
	"time"
)

func TestTapSoundPendingAndMute(t *testing.T) {
	s := &tapSound{queue: make(chan toneRequest, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	played := make(chan uint, 4)
	advance := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.play(ctx, func(ctx context.Context, freq uint) {
			played <- freq
			select {
			case <-advance:
			case <-ctx.Done():
			}
		})
	}()
	wait := func() uint {
		t.Helper()
		select {
		case freq := <-played:
			return freq
		case <-time.After(time.Second):
			t.Fatal("tone did not start")
			return 0
		}
	}
	if !s.enqueue(1) || wait() != 1 {
		t.Fatal("first tone was not played with the default state")
	}
	if !s.enqueue(2) || s.enqueue(3) {
		t.Fatal("busy playback must accept one waiting tone without blocking")
	}
	s.toggle()
	s.enqueue(4)
	s.toggle()
	if len(s.queue) != 1 {
		t.Fatal("muted request changed the queue")
	}
	close(advance)
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !s.enqueue(5) {
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("worker did not discard the stale tone")
		}
	}
	if got := wait(); got != 5 {
		t.Fatalf("played stale tone %d after toggling", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sound worker did not stop")
	}
}
