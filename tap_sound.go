package main

import (
	"context"
	"sync/atomic"
)

type toneRequest struct {
	frequency  uint
	generation uint64
}

type tapSound struct {
	generation atomic.Uint64 // Even generations are enabled; zero is the startup state.
	queue      chan toneRequest
}

func (s *tapSound) toggle() {
	s.generation.Add(1)
}

func (s *tapSound) enqueue(frequency uint) bool {
	generation := s.generation.Load()
	if generation%2 != 0 {
		return true // Muted, not a full queue.
	}
	select {
	case s.queue <- toneRequest{frequency, generation}:
		return true
	default:
		return false
	}
}

func (s *tapSound) play(ctx context.Context, beep func(context.Context, uint)) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case req := <-s.queue:
			if ctx.Err() == nil && req.generation == s.generation.Load() {
				beep(ctx, req.frequency)
			}
		}
	}
}
