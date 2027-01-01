// Package api is the panel's HTTP API (backend/api/openapi.yaml): REST under
// /api/v1, live events over WebSocket, and the static panel files.
package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"marmot/internal/alerts"
	"marmot/internal/doctor"
	"marmot/internal/node"
	"marmot/internal/store"
	"marmot/internal/telemetry"
	"marmot/internal/transport/httpx"
	transportTLS "marmot/internal/transport/tls"
	"marmot/internal/update"
)

// Config holds what the API needs. Node, Store and ConfigPath are required.
type Config struct {
	SignedUpdates   bool
	UpdateCheck     func(context.Context) (string, error)
	UpdateBackup    func(string, string, string) (string, error)
	Restart         func()
	ExternalTraffic bool
	Native          interface {
		Owns(string) bool
		Action(context.Context, string, string) (string, error)
	}
	FleetURL   string // optional HTTPS base URL for signed status reporting
	Node       *node.Node
	Store      *store.Store
	ConfigPath string // marmot.toml, read and written by the config endpoints
	WebFS      fs.FS  // embedded web panel fallback when api.web_root is unset
	Logs       *telemetry.LogHub
	Logger     *slog.Logger
	Version    string
}

// Login limits: per client address and per username, so neither a single
// address nor a botnet aimed at one account gets many guesses.
const (
	loginWindow       = 10 * time.Minute
	loginLimitPerIP   = 10
	loginLimitPerUser = 5
	maintenanceEvery  = 10 * time.Minute
	auditPruneEvery   = time.Hour
	shutdownGrace     = 5 * time.Second
	readHeaderTimeout = 10 * time.Second
)

// Server serves the panel API.
type Server struct {
	shared       sharedBook
	certificates certificateBook
	updater      panelUpdater
	AlertMonitor *alerts.Monitor
	restarts     restartBook
	bootstrap    bootstrapState
	units        *unitRegistry
	fleet        *fleetRegistry
	cfg          Config
	log          *slog.Logger
	decoy        *httpx.Decoy
	handler      http.Handler
	loginIP      *rateLimiter
	loginUser    *rateLimiter
	traffic      *trafficSampler
	now          func() time.Time
	auditPruned  time.Time // owned by maintain
	tuneKernel   func(apply bool) []doctor.SysctlChange

	speedTest      sync.Mutex
	cfgMu          sync.Mutex // serialises writes of marmot.toml
	accessWindow   time.Duration
	accessDeadline time.Time
	accessRevision string
	usedLinksMu    sync.Mutex
	usedLinks      map[string]time.Time // replay digest -> expiry
	idemp          *idempotencyStore
}

// New builds the server and its routes.
func New(cfg Config) (*Server, error) {
	if cfg.Node == nil || cfg.Store == nil || cfg.ConfigPath == "" {
		return nil, errors.New("api: node, store and config path are required")
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	decoy, _ := httpx.NewDecoy(map[string]any{"decoy": "nginx", "decoy_seed": cfg.Node.Config().Node.ID})
	s := &Server{
		cfg:       cfg,
		log:       log,
		decoy:     decoy,
		loginIP:   newRateLimiter(loginLimitPerIP, loginWindow),
		loginUser: newRateLimiter(loginLimitPerUser, loginWindow),
		now:       time.Now,
		usedLinks: make(map[string]time.Time),
		idemp:     newIdempotencyStore(filepath.Join(filepath.Dir(cfg.ConfigPath), ".marmot-idempotency.json")),
		updater:   panelUpdater{dir: update.PanelDir, queue: update.Queue},

		tuneKernel: doctor.TuneKernel,
	}
	fleet, err := loadFleet(cfg.Store, cfg.FleetURL)
	if err != nil {
		return nil, err
	}
	s.units, err = localUnits()
	if err != nil {
		return nil, err
	}
	if cfg.Native != nil {
		fallback := s.units.run
		s.units.run = func(ctx context.Context, action, name string) (string, error) {
			if cfg.Native.Owns(name) {
				state, err := cfg.Native.Action(ctx, action, name)
				if err == nil && action != "status" {
					err = cfg.Node.RefreshProfileListeners(name, action != "stop")
				}
				return state, err
			}
			return fallback(ctx, action, name)
		}
	}
	s.fleet = fleet
	if err := s.loadBootstrap(); err != nil {
		return nil, err
	}
	s.traffic = newTrafficSampler(cfg.Node, cfg.Store, log)
	s.handler = s.routes()
	s.initRestarts()
	cfg.Node.SetSharedHandler(s.sharedIncoming)
	s.certificates.init(s.restarts.running.DataDir)
	cfg.Node.InitTrials(s.restarts.running.DataDir, trialPort)
	s.RecordRevision()
	s.AlertMonitor = alerts.NewMonitor(s.restarts.running.DataDir, cfg.Node.Config().Node.ID, cfg.Node, func() alerts.Values { return alertMeasurements(cfg.ConfigPath) })
	return s, nil
}

// Handler returns the root handler (API, WebSocket and static files).
func (s *Server) Handler() http.Handler { return s.handler }

// Run serves on api.listen until ctx ends, then shuts down gracefully. It
// also runs the traffic sampler and periodic clean-up.
func (s *Server) Run(ctx context.Context) error {
	api := s.cfg.Node.Config().API
	ln, err := net.Listen("tcp", api.Listen)
	if err != nil {
		return fmt.Errorf("api listen %s: %w", api.Listen, err)
	}
	if api.TLSCert != "" {
		cert, err := tls.LoadX509KeyPair(api.TLSCert, api.TLSKey)
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("api tls: %w", err)
		}
		ln = tls.NewListener(ln, &tls.Config{GetCertificate: transportTLS.ReloadPair(api.TLSCert, api.TLSKey, cert), MinVersion: tls.VersionTLS12})
	}
	return s.serve(ctx, ln)
}

func (s *Server) serve(ctx context.Context, ln net.Listener) error {
	ctx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelDebug),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	var wg sync.WaitGroup
	wg.Go(func() { s.restartLoop(ctx) })
	wg.Go(func() { s.certLoop(ctx) })
	wg.Go(func() { s.consoleSamples(ctx) })
	if s.bootstrap.inventory != nil {
		wg.Go(func() { s.recoveryLoop(ctx) })
		wg.Go(func() { s.renewalLoop(ctx) })
	}
	if s.fleet.url != "" {
		wg.Go(func() { s.reportLoop(ctx) })
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		if !s.cfg.ExternalTraffic {
			s.traffic.run(ctx)
		}
	}()
	go func() {
		defer wg.Done()
		s.maintain(ctx)
	}()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	s.log.Info("panel api listening", "addr", ln.Addr().String())

	var err error
	select {
	case <-ctx.Done():
		// The parent is already cancelled; shutdown still needs its grace period.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
		err = srv.Shutdown(sctx)
		cancel()
		if serr := <-errc; err == nil && !errors.Is(serr, http.ErrServerClosed) {
			err = serr
		}
	case err = <-errc:
	}
	stopWorkers()
	wg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// maintain purges expired sessions and forgotten rate-limit entries, and
// applies the audit retention.
func (s *Server) maintain(ctx context.Context) {
	t := time.NewTicker(maintenanceEvery)
	defer t.Stop()
	for {
		s.pruneAudit(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.cfg.Store.PurgeExpired(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("purge sessions", "err", err)
		}
		s.loginIP.sweep()
		s.loginUser.sweep()
	}
}

// pruneAudit applies the audit retention, at most once per auditPruneEvery.
func (s *Server) pruneAudit(ctx context.Context) {
	now := s.now()
	if !s.auditPruned.IsZero() && now.Sub(s.auditPruned) < auditPruneEvery {
		return
	}
	s.auditPruned = now
	if err := s.cfg.Store.PruneAudit(ctx, store.DefaultAuditRetention()); err != nil && ctx.Err() == nil {
		s.log.Warn("prune audit log", "err", err)
	}
}
