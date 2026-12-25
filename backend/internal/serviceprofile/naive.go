package serviceprofile

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
)

// NaiveConfig builds the JSON configuration of a managed naive process: a
// server that answers like a real HTTPS site and tunnels CONNECT, or a client
// that exposes a local SOCKS a Marmot lane dials through (its `socks` option).
// The binary and its certificate are the administrator's; Marmot only writes
// the config and supervises the process. password is read from the unit's
// credential directory, so it never appears in a config the panel returns.
func NaiveConfig(p Profile, password string) ([]byte, error) {
	if err := p.validateNaive(); err != nil {
		return nil, err
	}
	cfg := map[string]any{"padding": true}
	if p.Role == "server" {
		// The listen host is the administrator's real domain, so naive gets
		// and serves its certificate; unauthenticated probes see that site.
		cfg["listen"] = "https://marmot:" + password + "@" + p.ServerName
		cfg["listen_addr"] = p.Addr
	} else {
		cfg["listen"] = "socks://" + p.Addr
		cfg["proxy"] = "https://marmot:" + password + "@" + p.ServerName
	}
	return json.MarshalIndent(cfg, "", "  ")
}

func (p Profile) validateNaive() error {
	if p.Device != "" || p.Local != "" || p.Peer != "" || p.Path != "" || p.ID != "" || p.MTU != 0 || p.GREKey != 0 {
		return errors.New("unexpected fields for naive")
	}
	if _, err := netip.ParseAddrPort(p.Addr); err != nil {
		return errors.New("naive addr must be host:port")
	}
	// ServerName is host:port: the client's proxy target, or the server's own
	// public endpoint whose certificate naive manages.
	host, port, ok := strings.Cut(p.ServerName, ":")
	if !ok || host == "" || port == "" || strings.ContainsAny(p.ServerName, " /?#@\r\n\t") {
		return errors.New("naive serverName must be host:port")
	}
	if p.Role != "server" && p.Role != "client" {
		return errors.New("naive role must be server or client")
	}
	return nil
}
