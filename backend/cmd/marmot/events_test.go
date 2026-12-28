package main

import (
	"slices"
	"testing"

	"marmot/internal/config"
	"marmot/internal/node"
)

type fakeNode struct {
	events chan node.Event
	cfg    config.Config
}

func (f *fakeNode) Subscribe() (<-chan node.Event, func()) {
	return f.events, func() { close(f.events) }
}
func (f *fakeNode) Config() *config.Config { return &f.cfg }

func TestFollowNodeHandlesEveryEventOnce(t *testing.T) {
	n := &fakeNode{events: make(chan node.Event, 8)}
	n.cfg.Telemetry.LogLevel = "debug"
	var switched []string
	var applied []string
	stop := followNode(n,
		func(e node.Event) { switched = append(switched, e.Type) },
		func(c *config.Config) { applied = append(applied, c.Telemetry.LogLevel) })
	sent := []string{node.EventFailover, node.EventConfigApplied, node.EventRotation, node.EventFailover}
	for _, typ := range sent {
		n.events <- node.Event{Type: typ}
	}
	stop() // returns once the queued events are handled
	if !slices.Equal(switched, sent) {
		t.Error("alert rules saw", switched)
	}
	if !slices.Equal(applied, []string{"debug"}) {
		t.Error("configuration followed", applied)
	}
}
