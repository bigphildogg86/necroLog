package discord

import (
	"context"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

// routingSink selects one destination for each event, so retrying one channel
// never repeats delivery to a different channel that already succeeded.
type routingSink struct {
	fallback *Sink
	routes   map[string]*Sink
}

func WithRoutes(fallback *Sink, routes map[string]*Sink) notify.Sink {
	if len(routes) == 0 {
		if fallback == nil {
			return nil
		}
		return fallback
	}
	return &routingSink{fallback: fallback, routes: routes}
}

func (s *routingSink) Name() string { return "discord" }

func (s *routingSink) Send(ctx context.Context, event notify.Event) error {
	if sink := s.routes[event.Kind]; sink != nil {
		return sink.Send(ctx, event)
	}
	if s.fallback == nil {
		return nil
	}
	return s.fallback.Send(ctx, event)
}
