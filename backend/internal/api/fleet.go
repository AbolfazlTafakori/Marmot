package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/store"
)

const reportPeriod = 30 * time.Second

type fleetIdentity struct {
	ID  string `json:"id"`
	Key string `json:"publicKey"`
}

type fleetReport struct {
	Resources *consoleResources `json:"resources,omitempty"`
	ID        string            `json:"id"`
	Challenge string            `json:"challenge"`
	At        int64             `json:"at"`
	Version   string            `json:"version"`
	Running   bool              `json:"running"`
	Sessions  int               `json:"sessions"`
	Connected int               `json:"connected,omitempty"`
	Streams   int               `json:"streams"`
	Tunnels   int               `json:"tunnels"`
	Ready     int               `json:"ready"`
}

type signedReport struct {
	Report    fleetReport `json:"report"`
	Signature []byte      `json:"signature"`
}

func (r fleetReport) message() []byte {
	data, _ := json.Marshal(r)
	return append([]byte("marmot/fleet/status/v1\x00"), data...)
}

type fleetEntry struct {
	checking    bool
	provisional bool
	key         ed25519.PublicKey
	nonce       string
	report      *fleetReport
	seen        time.Time
}

type fleetRegistry struct {
	mu      sync.RWMutex
	entries map[string]*fleetEntry
	url     string
	sent    time.Time
}

func loadFleet(st *store.Store, target string) (*fleetRegistry, error) {
	if target != "" {
		u, err := url.Parse(target)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, errors.New("MARMOT_FLEET_URL must be an HTTPS panel URL without credentials, query or fragment")
		}
	}
	keys, err := st.FleetKeys(context.Background())
	if err != nil {
		return nil, err
	}
	f := &fleetRegistry{entries: map[string]*fleetEntry{}, url: strings.TrimRight(target, "/")}
	for id, key := range keys {
		pub, err := config.ParsePublicKey(key)
		if err != nil {
			return nil, err
		}
		f.entries[id] = &fleetEntry{key: pub, nonce: rand.Text()}
	}
	return f, nil
}

type fleetView struct {
	fleetIdentity
	State    string       `json:"state"`
	LastSeen int64        `json:"lastSeen,omitempty"`
	Report   *fleetReport `json:"report,omitempty"`
}

func (f *fleetRegistry) views(now time.Time) ([]fleetView, int64) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]fleetView, 0, len(f.entries))
	for id, n := range f.entries {
		if n.provisional {
			continue
		}
		v := fleetView{fleetIdentity: fleetIdentity{id, config.FormatPublicKey(n.key)}, State: "pending"}
		if n.report != nil {
			v.LastSeen = n.seen.Unix()
			v.State = "fresh"
			if now.Sub(n.seen) >= 3*reportPeriod {
				v.State = "stale"
			}
			copyReport := *n.report
			copyReport.Challenge = ""
			copyReport.Connected = 0
			v.Report = &copyReport
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	var sent int64
	if !f.sent.IsZero() {
		sent = f.sent.Unix()
	}
	return out, sent
}

func (s *Server) handleFleet(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	rows, last := s.fleet.views(s.now())
	writeJSON(w, 200, map[string]any{"nodes": rows, "local": fleetIdentity{s.cfg.Node.Config().Node.ID, config.FormatPublicKey(s.cfg.Node.PublicKey())}, "reporting": s.fleet.url != "", "lastSent": last})
}

func (s *Server) enrollFleet(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req fleetIdentity
	if !decodeJSON(w, r, &req) {
		return
	}
	key, err := config.ParsePublicKey(req.Key)
	_, badID := core.ParseNodeID(req.ID)
	if err != nil || badID != nil || req.ID == s.cfg.Node.Config().Node.ID || key.Equal(s.cfg.Node.PublicKey()) || req.Key != config.FormatPublicKey(key) {
		writeError(w, 422, "bad_identity", "expected a distinct remote node ID and public key")
		return
	}
	f := s.fleet
	f.mu.Lock()
	if e := f.entries[req.ID]; e != nil && e.provisional {
		f.mu.Unlock()
		writeError(w, 409, "busy", "installation pending")
		return
	}
	err = s.cfg.Store.EnrollNode(r.Context(), req.ID, req.Key)
	if err == nil {
		f.entries[req.ID] = &fleetEntry{key: key, nonce: rand.Text()}
	}
	f.mu.Unlock()
	if errors.Is(err, store.ErrDuplicate) {
		writeError(w, 409, "duplicate", "node ID or key already enrolled")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	s.audit(r, a, "fleet.enroll", req.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) forgetFleet(w http.ResponseWriter, r *http.Request, a *authCtx) {
	if !s.bootstrap.busy.CompareAndSwap(false, true) {
		writeError(w, 409, "busy", "installation pending")
		return
	}
	defer s.bootstrap.busy.Store(false)
	id := r.PathValue("nodeId")
	key := r.Header.Get("If-Match")
	if key == "" {
		writeError(w, 428, "key_required", "expected pinned public key")
		return
	}
	f := s.fleet
	f.mu.Lock()
	err := s.cfg.Store.ForgetNode(r.Context(), id, key)
	if err == nil {
		delete(f.entries, id)
	}
	f.mu.Unlock()
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, 409, "changed", "enrollment changed")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	s.audit(r, a, "fleet.forget", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) fleetChallenge(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Marmot-Fleet-Metrics", "v1")
	nonce := rand.Text()
	s.fleet.mu.RLock()
	if n := s.fleet.entries[r.PathValue("nodeId")]; n != nil {
		nonce = n.nonce
		if n.provisional || n.checking {
			w.Header().Set("Marmot-Fleet-Check", "peers")
		}
	}
	s.fleet.mu.RUnlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, nonce)
}

func (s *Server) receiveReport(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.NotFound(w, r)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = http.NewResponseController(w).SetReadDeadline(time.Time{}) }()
	var msg signedReport
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&msg) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, 400, "invalid", "invalid report")
		return
	}
	if !s.fleet.accept(msg, s.now()) {
		writeError(w, 403, "rejected", "report rejected")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *fleetRegistry) accept(msg signedReport, now time.Time) bool {
	r := msg.Report
	if r.At < now.Add(-time.Minute).Unix() || r.At > now.Add(time.Minute).Unix() || len(r.Version) > 128 || r.Connected < 0 || r.Connected > r.Sessions || r.Sessions < 0 || r.Streams < 0 || r.Ready < 0 || r.Ready > r.Tunnels {
		return false
	}
	f.mu.RLock()
	n := f.entries[r.ID]
	matches := n != nil && n.nonce == r.Challenge
	f.mu.RUnlock()
	if !matches || !ed25519.Verify(n.key, r.message(), msg.Signature) {
		return false
	}
	// A concurrent revocation or another successful report invalidates the challenge.
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.entries[r.ID] != n || n.nonce != r.Challenge {
		return false
	}
	n.report = &r
	n.seen = now
	n.nonce = rand.Text()
	return true
}
