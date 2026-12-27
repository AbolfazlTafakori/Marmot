package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"marmot/internal/alerts"
	"marmot/internal/api"
	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/entryfailover"
	"marmot/internal/generation"
	"marmot/internal/native"
	"marmot/internal/node"
	"marmot/internal/store"
	"marmot/internal/telemetry"
	"marmot/internal/transport"
	"marmot/internal/webui"
)

var errRestartRequested = errors.New("supervised panel restart")

// cmdRun runs the node, the panel API and the metrics endpoint until
// SIGINT or SIGTERM. SIGHUP re-reads the configuration file.
func cmdRun(args []string) error {
	path, err := configFlag("run", args)
	if err != nil {
		return err
	}
	if err := transport.Check(); err != nil {
		return err
	}
	if _, recoveryErr := api.RecoverConfigFile(path); recoveryErr != nil {
		slog.Warn("config recovery incomplete, checking primary configuration")
	}
	loaded, err := config.LoadFile(path)
	if err != nil {
		return err
	}
	cfg := loaded.Config
	level := new(slog.LevelVar)
	setLevel(level, cfg.Telemetry.LogLevel)
	log, logs := telemetry.NewLogger(os.Stderr, level, slog.LevelWarn)
	track := func(c *config.Config) {
		var ips []string
		ips = append(ips, c.Local.IPv4Pool...)
		ips = append(ips, c.Local.IPv6Pool...)
		for peerIndex := range c.Peers {
			peer := &c.Peers[peerIndex]
			ips = append(ips, peer.IPv4Pool...)
			ips = append(ips, peer.IPv6Pool...)
		}
		logs.SetNodeIPs(ips)
	}
	track(cfg)
	for _, w := range loaded.Warnings {
		log.Warn("config warning", "path", w.Path, "detail", w.Message)
	}
	if limit := telemetry.ApplyMemoryLimit(); limit > 0 {
		log.Info("automatic Go memory budget", "bytes", limit)
	}

	id, err := crypto.LoadIdentity(cfg.Node.IdentityKeyFile)
	if err != nil {
		return fmt.Errorf("%w (create one with: marmot keygen -out %s)", err, cfg.Node.IdentityKeyFile)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go telemetry.WatchMemory(ctx)

	worker := os.Getenv("MARMOT_GENERATION") == "worker"
	var aggregate func(*node.Status)
	if worker && os.Getenv("MARMOT_METERS") == "1" {
		aggregate = generation.Aggregate
	}
	dataDir := cfg.API.DataDir
	if worker {
		dataDir = ".."
	}
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if os.Getenv("MARMOT_GENERATION") == "supervise" {
		return generation.Supervise(ctx, cfg, func(c context.Context, read func() node.Status) { api.SampleFleet(c, read, st, log) })
	}
	if n, err := st.CountAdmins(ctx); err == nil && n == 0 {
		log.Warn("no panel administrators yet; create one with: marmot admin create -config " + path + " -username NAME")
	}

	n, err := node.New(cfg, id, node.Options{Aggregate: aggregate, ExternalSteering: worker, Version: version, Logger: log, QuotaStore: st})
	if err != nil {
		return err
	}
	links, err := native.Start(ctx, os.Getenv("MARMOT_NATIVE_UNITS"), os.Getenv("MARMOT_MANAGED_UNITS"))
	if err != nil {
		return err
	}
	defer links.Close()
	if err := n.Start(); err != nil {
		return err
	}
	if !worker && os.Getenv("MARMOT_FLEET_URL") != "" && cfg.API.DataDir == "." && cfg.API.Listen == "127.0.0.1:7443" {
		closer, e := maintenanceSocket(".", n.HoldIfIdle)
		if e != nil {
			_ = n.Stop()
			return e
		}
		defer func() { _ = closer.Close() }()
	}
	restart := make(chan struct{}, 1)
	var request func()
	if !worker && os.Getenv("MARMOT_RESTART_SUPERVISED") == "on-failure" {
		request = func() {
			select {
			case restart <- struct{}{}:
			default:
			}
		}
	}
	srv, err := api.New(api.Config{SignedUpdates: releaseKey != "" && !worker, UpdateCheck: releaseCheck, UpdateBackup: updateBackup, Restart: request, ExternalTraffic: aggregate != nil, Native: generation.Links{Group: links, Shared: os.Getenv("MARMOT_SHARED_KERNEL")}, FleetURL: os.Getenv("MARMOT_FLEET_URL"), Node: n, Store: st, ConfigPath: path, WebFS: webui.DistFS(), Logs: logs,
		Logger: log.With("component", "api"), Version: version})
	if err != nil {
		_ = n.Stop()
		return err
	}

	// Alerts go with the panel: of two fleet generations only one runs it.
	panel := func(ctx context.Context) error {
		ctx, cancel := context.WithCancel(ctx)
		var bg sync.WaitGroup
		bg.Go(func() { alerts.Run(ctx, n, log.With("component", "alerts")) })
		bg.Go(func() { entryfailover.Run(ctx, n, log.With("component", "entry_failover")) })
		defer func() { cancel(); bg.Wait() }()
		return srv.Run(ctx)
	}
	if worker {
		defer func() { _ = n.Stop() }()
		return generation.Serve(ctx, n, panel)
	}
	var wg sync.WaitGroup
	errc := make(chan error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := panel(ctx); err != nil {
			errc <- fmt.Errorf("panel api: %w", err)
		}
	}()
	if addr := cfg.Telemetry.MetricsListen; addr != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := serveMetrics(ctx, addr, n, log); err != nil {
				errc <- fmt.Errorf("metrics: %w", err)
			}
		}()
	}

	events, unsubscribe := n.Subscribe()
	defer unsubscribe()
	reload := reloadSignal()
	var runErr error
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-restart:
			runErr = errRestartRequested
			stop()
			break loop
		case runErr = <-errc:
			stop()
			break loop
		case e := <-events:
			srv.AlertMonitor.Switch(e)
			// The panel can change the log level; follow it.
			if e.Type == node.EventConfigApplied {
				setLevel(level, n.Config().Telemetry.LogLevel)
				track(n.Config())
			}
		case <-reload:
			l, err := config.LoadFile(path)
			if err != nil {
				log.Error("reload rejected; keeping the running config", "err", err)
				continue
			}
			if err := n.Reload(l.Config); err != nil {
				log.Error("reload applied with errors", "err", err)
			}
		}
	}
	wg.Wait()
	if err := n.Stop(); err != nil && !errors.Is(err, node.ErrNotRunning) {
		return err
	}
	return runErr
}

// serveMetrics serves Prometheus metrics on their own listener, so the
// panel port never exposes them.
func serveMetrics(ctx context.Context, addr string, n *node.Node, log *slog.Logger) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", telemetry.Handler(func() []telemetry.Metric { return api.Metrics(n) }))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("metrics listening", "addr", ln.Addr().String())
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case err := <-errc:
		return err
	}
}

func setLevel(v *slog.LevelVar, s string) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err == nil {
		v.Set(l)
	}
}
