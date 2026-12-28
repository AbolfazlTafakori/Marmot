package main

import (
	"context"
	"log/slog"
	"sync"

	"marmot/internal/alerts"
	"marmot/internal/api"
	"marmot/internal/entryfailover"
	"marmot/internal/node"
)

// panelService runs the panel API and the jobs that go with it until ctx
// ends. Of two fleet generations only one runs it.
func panelService(srv *api.Server, n *node.Node, log *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		ctx, cancel := context.WithCancel(ctx)
		var bg sync.WaitGroup
		bg.Go(func() { alerts.Run(ctx, n, log.With("component", "alerts"), srv.AlertMonitor) })
		bg.Go(func() { entryfailover.Run(ctx, n, log.With("component", "entry_failover")) })
		defer func() { cancel(); bg.Wait() }()
		return srv.Run(ctx)
	}
}
