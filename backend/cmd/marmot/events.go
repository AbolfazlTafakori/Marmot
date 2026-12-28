package main

import (
	"marmot/internal/config"
	"marmot/internal/node"
)

// followNode gives every event of the node to failover, and each newly
// applied configuration to applied. The returned function ends the
// subscription and waits until what is queued has been handled.
func followNode(n interface {
	Subscribe() (<-chan node.Event, func())
	Config() *config.Config
}, failover func(node.Event), applied func(*config.Config)) (stop func()) {
	events, unsubscribe := n.Subscribe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range events {
			failover(e)
			if e.Type == node.EventConfigApplied {
				applied(n.Config())
			}
		}
	}()
	return func() { unsubscribe(); <-done }
}
