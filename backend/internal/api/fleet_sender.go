package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"marmot/internal/node"
)

func (s *Server) reportLoop(ctx context.Context) {
	client := &http.Client{Transport: &http.Transport{MaxResponseHeaderBytes: 16384, IdleConnTimeout: reportPeriod * 2}}
	defer client.CloseIdleConnections()
	ticker := time.NewTicker(reportPeriod)
	defer ticker.Stop()
	failed := false
	for ctx.Err() == nil {
		err := s.pushReport(ctx, client)
		if err != nil && !failed && ctx.Err() == nil {
			s.log.Warn("fleet report failed", "err", err)
		}
		if err == nil && failed {
			s.log.Info("fleet reporting resumed")
		}
		failed = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) pushReport(parent context.Context, client *http.Client) error {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	// A handoff can rotate the challenge between GET and POST. Retry once
	// with a fresh challenge and signature, within the original time budget.
	err := s.sendReport(ctx, client)
	if errors.Is(err, errReportRejected) {
		return s.sendReport(ctx, client)
	}
	return err
}

var errReportRejected = errors.New("fleet report rejected")

func (s *Server) sendReport(ctx context.Context, client *http.Client) error {
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base := s.fleet.url + "/api/v1/fleet/"
	id := s.cfg.Node.Config().Node.ID
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, base+url.PathEscape(id)+"/challenge", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(get)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 256))
	_ = res.Body.Close()
	var challenge string
	if err != nil || res.StatusCode != 200 || len(data) >= 256 || json.Unmarshal(data, &challenge) != nil || len(challenge) < 20 || len(challenge) > 64 {
		return errors.New("invalid fleet challenge")
	}
	st := s.cfg.Node.Snapshot()
	report := fleetReport{ID: st.NodeID, At: s.now().Unix(), Version: st.Version, Running: st.Running, Challenge: challenge}
	if res.Header.Get("Marmot-Fleet-Metrics") == "v1" {
		report.Resources = s.resources()
	}
	// Older controllers require the original signed payload. Only include
	// the distinct peer count when requested during group enrollment.
	checkPeers := res.Header.Get("Marmot-Fleet-Check") == "peers"
	if checkPeers {
		for _, p := range s.cfg.Node.LocalSnapshot().Peers {
			if !p.QuotaExceeded && (p.State == node.PeerUp || p.State == node.PeerRelayed) {
				report.Connected++
			}
		}
	}
	for i := range st.Peers {
		sessions := st.Peers[i].Sessions
		report.Sessions += len(sessions)

		for j := range sessions {
			report.Streams += sessions[j].Streams
		}
	}
	tunnels := s.cfg.Node.Tunnels()
	report.Tunnels = len(tunnels)
	for i := range tunnels {
		if tunnels[i].State == node.TunnelStateReady {
			report.Ready++
		}
	}
	body, err := json.Marshal(signedReport{Report: report, Signature: s.cfg.Node.Sign(report.message())})
	if err != nil {
		return err
	}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"report", bytes.NewReader(body))
	if err != nil {
		return err
	}
	post.Header.Set("Content-Type", "application/json")
	ack, err := c.Do(post)
	if err != nil {
		return err
	}
	_ = ack.Body.Close()
	if ack.StatusCode == http.StatusForbidden {
		return errReportRejected
	}
	if ack.StatusCode != http.StatusNoContent {
		return fmt.Errorf("fleet report status %d", ack.StatusCode)
	}
	s.fleet.mu.Lock()
	s.fleet.sent = s.now()
	s.fleet.mu.Unlock()
	return nil
}
