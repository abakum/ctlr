//go:build linux || darwin

package main

import (
	"context"
	"testing"
	"time"
)

func TestStopTapSoundCancelsPlayback(t *testing.T) {
	started := make(chan uint, 2)
	sound, stop := startTapSound(context.Background(), func(ctx context.Context, freq uint) {
		started <- freq
		<-ctx.Done()
	})
	defer stop()
	sound.enqueue(1)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("playback did not start")
	}
	if !sound.enqueue(2) {
		t.Fatal("could not queue pending tone")
	}
	stop()
	select {
	case freq := <-started:
		t.Fatalf("started pending tone %d after cancellation", freq)
	default:
	}
}
