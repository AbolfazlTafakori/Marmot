// Command marmot-carrier renders a fixed-destination Xray configuration.
// Read a JSON array from stdin. Output contains credentials, so callers
// should pipe it directly to the helper or use a private file.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

type profile struct {
	Mode, Role, ServerName, ID, Path, CertFile, KeyFile, CAFile string
	Listen, Remote, Local                                       netip.AddrPort
	Source                                                      netip.Addr
}
type obj = map[string]any

func main() {
	if err := dispatch(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func render(in io.Reader, out io.Writer) error {
	profiles, err := decode(in)
	if err != nil {
		return err
	}
	return encode(profiles, out)
}
func decode(in io.Reader) ([]profile, error) {
	var profiles []profile
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&profiles); err != nil {
		return nil, errors.New("invalid profile JSON")
	}
	if dec.Decode(new(any)) != io.EOF || len(profiles) == 0 {
		return nil, errors.New("expected one nonempty profile array")
	}
	if len(profiles) > 128 {
		return nil, errors.New("too many profiles")
	}
	for i := range profiles {
		a := profiles[i].Listen
		for j := 0; j < i; j++ {
			b := profiles[j].Listen
			if a.Port() == b.Port() && (a.Addr().Unmap() == b.Addr().Unmap() || a.Addr().IsUnspecified() || b.Addr().IsUnspecified()) {
				return nil, fmt.Errorf("listener conflict between profiles %d and %d", j+1, i+1)
			}
		}
	}
	return profiles, nil
}
func encode(profiles []profile, out io.Writer) error {
	var inputs, rules []obj
	outputs := []obj{{"tag": "reject", "protocol": "blackhole"}}

	for i := range profiles {
		p := &profiles[i]
		tag := fmt.Sprintf("path-%d", i+1)
		input, output, err := p.compile(tag)
		if err != nil {
			return fmt.Errorf("profile %d: %w", i+1, err)
		}
		inputs = append(inputs, input)
		outputs = append(outputs, output)
		rules = append(rules, obj{"type": "field", "inboundTag": []string{tag}, "network": "tcp", "ip": []string{"127.0.0.1/32"}, "port": "443", "outboundTag": tag + "-out"})
	}
	return json.NewEncoder(out).Encode(obj{"log": obj{"loglevel": "warning"}, "inbounds": inputs, "outbounds": outputs, "routing": obj{"domainStrategy": "AsIs", "rules": rules}})
}

func (p *profile) compile(tag string) (obj, obj, error) {
	if !p.Listen.IsValid() || p.Listen.Port() == 0 || p.Listen.Addr().Zone() != "" {
		return nil, nil, errors.New("invalid listen address")
	}
	id, err := uuid.Parse(p.ID)
	if err != nil || id == uuid.Nil || id.String() != p.ID {
		return nil, nil, errors.New("canonical nonzero UUID required")
	}
	if p.ServerName == "" || strings.ContainsAny(p.ServerName, " /?#@\r\n\t") {
		return nil, nil, errors.New("invalid TLS name")
	}
	user := obj{"id": p.ID}
	tlsSettings := obj{"minVersion": "1.3"}
	stream := obj{"security": "tls", "tlsSettings": tlsSettings}
	switch p.Mode {
	case "xhttp":
		if len(p.Path) < 2 || p.Path[0] != '/' || strings.ContainsAny(p.Path, "?# \\%\t\r\n") || strings.Contains(p.Path, "..") {
			return nil, nil, errors.New("explicit XHTTP path required")
		}
		tlsSettings["alpn"] = []string{"h2"}
		stream["network"] = "xhttp"
		stream["xhttpSettings"] = obj{"mode": "stream-up", "path": p.Path, "host": p.ServerName, "xmux": obj{"maxConcurrency": 1}}
	case "vision":
		if p.Path != "" {
			return nil, nil, errors.New("unexpected path for Vision")
		}
		stream["network"] = "raw"
		user["flow"] = "xtls-rprx-vision"
	default:
		return nil, nil, errors.New("unsupported mode")
	}
	input := obj{"tag": tag, "listen": p.Listen.Addr().String(), "port": p.Listen.Port()}
	output := obj{"tag": tag + "-out"}
	switch p.Role {
	case "server":
		if !p.Local.Addr().IsLoopback() || p.Local.Port() == 0 || p.Local.Addr().Zone() != "" || p.Remote.IsValid() || p.Source.IsValid() || p.CAFile != "" || p.Local.Port() == p.Listen.Port() {
			return nil, nil, errors.New("server requires a separate loopback Marmot destination")
		}
		cert, err := tls.LoadX509KeyPair(p.CertFile, p.KeyFile)
		if err != nil {
			return nil, nil, errors.New("invalid certificate/key pair")
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil || leaf.VerifyHostname(p.ServerName) != nil || time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
			return nil, nil, errors.New("wrong certificate name or validity period")
		}
		tlsSettings["certificates"] = []obj{{"certificateFile": p.CertFile, "keyFile": p.KeyFile}}
		input["protocol"] = "vless"
		input["settings"] = obj{"clients": []obj{user}, "decryption": "none"}
		input["streamSettings"] = stream
		output["protocol"] = "freedom"
		output["settings"] = obj{"redirect": p.Local.String()}
	case "client":
		if !p.Listen.Addr().IsLoopback() || !p.Remote.IsValid() || p.Remote.Port() == 0 || p.Remote.Addr().IsUnspecified() || p.Remote.Addr().Zone() != "" || p.Local.IsValid() || p.KeyFile != "" || p.CertFile != "" || p.Remote == p.Listen {
			return nil, nil, errors.New("client requires a loopback listener and remote endpoint")
		}
		if p.Source.IsValid() {
			if p.Source.IsUnspecified() || p.Source.Zone() != "" || p.Source.BitLen() != p.Remote.Addr().BitLen() {
				return nil, nil, errors.New("invalid source address")
			}
			output["sendThrough"] = p.Source.String()
		}
		tlsSettings["serverName"] = p.ServerName
		if p.CAFile != "" {
			pem, err := os.ReadFile(p.CAFile)
			if err != nil || !x509.NewCertPool().AppendCertsFromPEM(pem) {
				return nil, nil, errors.New("invalid trust anchor")
			}
			tlsSettings["certificates"] = []obj{{"certificateFile": p.CAFile, "usage": "verify"}}
			tlsSettings["disableSystemRoot"] = true
		}
		input["protocol"] = "dokodemo-door"
		input["settings"] = obj{"address": "127.0.0.1", "port": 443, "network": "tcp"}
		user["encryption"] = "none"
		output["protocol"] = "vless"
		output["settings"] = obj{"vnext": []obj{{"address": p.Remote.Addr().String(), "port": p.Remote.Port(), "users": []obj{user}}}}
		output["streamSettings"] = stream
	default:
		return nil, nil, errors.New("role must be server or client")
	}
	return input, output, nil
}
