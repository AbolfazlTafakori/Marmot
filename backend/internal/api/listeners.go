package api

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"time"

	"marmot/internal/config"
	"marmot/internal/transport"
	mtls "marmot/internal/transport/tls"
)

func listenerID(l config.TransportListen) string {
	if l.Port != 0 {
		return fmt.Sprintf("%s:%d", l.Transport, l.Port)
	}
	return fmt.Sprintf("%s:%d-%d", l.Transport, l.PortRange.Lo, l.PortRange.Hi)
}
func listenPorts(l config.TransportListen) (int, int) {
	if l.Port != 0 {
		return int(l.Port), int(l.Port)
	}
	return int(l.PortRange.Lo), int(l.PortRange.Hi)
}
func affectedPeers(c *config.Config, l config.TransportListen) (peers, only []string) {
	lo, hi := listenPorts(l)
	for pIndex := range c.Peers {
		p := &c.Peers[pIndex]
		matches, other := false, false
		for _, e := range p.Endpoints {
			hit := false
			if e.Transport == l.Transport {
				for _, port := range e.Ports {
					if int(port) >= lo && int(port) <= hi {
						hit = true
					} else {
						other = true
					}
				}
				if !e.PortRange.IsZero() && int(e.PortRange.Lo) <= hi && int(e.PortRange.Hi) >= lo {
					hit = true
					if int(e.PortRange.Lo) < lo || int(e.PortRange.Hi) > hi {
						other = true
					}
				}
			}
			if hit {
				matches = true
			} else {
				other = true
			}
		}
		if len(p.Endpoints) == 0 {
			matches = true
			other = len(c.TransportListen) > 1
		}
		if matches {
			peers = append(peers, p.ID)
			if !other {
				only = append(only, p.ID)
			}
		}
	}
	return
}
func (s *Server) listenerRows(c *config.Config, viewer bool) []map[string]any {
	active := map[string]bool{}
	for _, l := range s.cfg.Node.Snapshot().Listeners {
		_, port, _ := net.SplitHostPort(l.Addr)
		active[l.Transport+":"+port] = true
	}
	rows := []map[string]any{}
	for _, l := range c.TransportListen {
		opts := maps.Clone(l.Options)
		delete(opts, "ech_key")
		if viewer {
			opts = stripSecretOpts(opts)
		}
		lo, hi := listenPorts(l)
		ok := true
		for p := lo; p <= hi; p++ {
			if !active[l.Transport+":"+strconv.Itoa(p)] {
				ok = false
				break
			}
		}
		peers, only := affectedPeers(c, l)
		if opts == nil {
			opts = map[string]any{}
		}
		row := map[string]any{"identity": listenerID(l), "transport": l.Transport, "options": opts, "listening": ok, "peers": append([]string{}, peers...), "onlyRoute": append([]string{}, only...)}
		if l.Port != 0 {
			row["port"] = l.Port
		} else {
			row["portRange"] = fmt.Sprintf("%d-%d", lo, hi)
		}
		rows = append(rows, row)
	}
	return rows
}

func inspectPair(cert, key string, expiry bool) (*x509.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil || len(pair.Certificate) == 0 {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return nil, badSetting("unable to read certificate or key")
		}
		return nil, badSetting("invalid certificate and key pair")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, badSetting("invalid certificate and key pair")
	}
	now := time.Now()
	if expiry && (now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter)) {
		return nil, badSetting("certificate expired or not yet valid")
	}
	return leaf, nil
}
func checkPair(cert, key, _ string, expiry bool) error {
	_, err := inspectPair(cert, key, expiry)
	return err
}
func collision(c *config.Config, idx, lo, hi int) error {
	in := func(p uint16) bool { return int(p) >= lo && int(p) <= hi }
	for i, other := range c.TransportListen {
		a, b := listenPorts(other)
		if i != idx && a <= hi && b >= lo {
			return badSetting("port conflict: " + listenerID(other))
		}
	}
	for _, p := range c.Steering.ProtectedPorts {
		if in(p) {
			return badSetting("port conflict: SSH / protected_ports")
		}
	}
	for _, p := range append(append([]uint16{}, c.Steering.TunneledPorts...), c.Steering.VIPControlPorts...) {
		if in(p) {
			return badSetting("port conflict: steering " + strconv.Itoa(int(p)))
		}
	}
	for tIndex := range c.Tunnels {
		t := &c.Tunnels[tIndex]
		for vIndex := range t.Services {
			v := &t.Services[vIndex]
			if in(v.Port) && v.Direction() != "exit" {
				return badSetting("port conflict: " + t.ID + "/" + v.ID)
			}
		}
	}
	for label, addr := range map[string]string{"api.listen": c.API.Listen, "metrics": c.Telemetry.MetricsListen, "socks5": c.SOCKS5.Listen, "split_dns": c.SOCKS5.SplitDNSListen} {
		if label == "socks5" && !c.SOCKS5.Enabled {
			continue
		}
		_, p, _ := net.SplitHostPort(addr)
		n, _ := strconv.Atoi(p)
		if n >= lo && n <= hi {
			return badSetting("port conflict: " + label)
		}
	}
	return nil
}
func editListener(doc map[string]any, c *config.Config, in localEdit, out map[string]any) error {
	rows, _ := doc["transport_listen"].([]map[string]any)
	if len(rows) != len(c.TransportListen) {
		return badSetting("listener table is not editable")
	}
	idx := -1
	opts := map[string]any{}
	if in.Operation != "create" {
		for i, l := range c.TransportListen {
			if listenerID(l) == in.Identity {
				if idx >= 0 {
					return staleSetting()
				}
				idx = i
			}
		}
		if idx < 0 {
			return staleSetting()
		}
		old := c.TransportListen[idx]
		peers, only := affectedPeers(c, old)
		out["affected"], out["onlyRoute"] = append([]string{}, peers...), append([]string{}, only...) // never null
		if in.Operation == "delete" {
			if len(rows) == 1 {
				delete(doc, "transport_listen")
			} else {
				doc["transport_listen"] = append(rows[:idx], rows[idx+1:]...)
			}
			return nil
		}
		if in.Operation != "update" {
			return badSetting("invalid operation")
		}
		if old.Transport == in.Transport {
			opts = asTable(rows[idx]["options"])
		}
	}
	tr, err := transport.Get(in.Transport)
	if err != nil {
		return badSetting("transport unavailable")
	}
	if (in.Port == 0) == (in.PortRange == "") {
		return badSetting("choose one port or range")
	}
	row := map[string]any{"transport": in.Transport}
	lo, hi := int(in.Port), int(in.Port)
	if in.Port != 0 {
		row["port"] = int64(in.Port)
	} else {
		var span config.PortRange
		if span.UnmarshalText([]byte(in.PortRange)) != nil || span.Hi-span.Lo >= 256 || tr.Kind() != transport.Datagram {
			return badSetting("range requires a datagram transport and up to 256 ports")
		}
		row["port_range"] = in.PortRange
		lo, hi = int(span.Lo), int(span.Hi)
	}
	if err := collision(c, idx, lo, hi); err != nil {
		return err
	}
	for k, v := range in.Values {
		if k == "ech_key" || k == "ech" || k == "ignore_ping" && in.Transport != "icmp" || k == "loopback_only" && in.Transport != "tcp" {
			return badSetting("unsupported listener option")
		}
		if v == nil {
			delete(opts, k)
		} else {
			opts[k] = tomlValue(v)
		}
	}
	cert, _ := opts["cert_file"].(string)
	key, _ := opts["key_file"].(string)
	if cert != "" || key != "" && in.Transport != "ssh" || in.Transport == "https" || in.Transport == "masque" || in.Transport == "http2" && opts["tls"] != false {
		if err := checkPair(cert, key, "", false); err != nil {
			return err
		}
	}
	if in.ECHName != "" {
		if !slices.Contains([]string{"tls", "ws", "grpc", "cover", "tide", "https", "http2", "masque", "quic", "quicv2"}, in.Transport) || opts["tls"] == false {
			return badSetting("ECH requires TLS")
		}
		pub, secret, err := mtls.GenerateECHKey(in.ECHName)
		if err != nil {
			return badSetting("invalid ECH public name")
		}
		opts["ech"] = pub
		opts["ech_key"] = secret
	}
	if len(opts) > 0 {
		row["options"] = opts
	}
	if idx >= 0 {
		rows[idx] = row
	} else {
		rows = append(rows, row)
	}
	doc["transport_listen"] = rows
	return nil
}
