// Package carrier compiles fixed-destination profiles for both Xray runtimes.
package carrier

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"marmot/internal/serviceprofile"
)

// Profile describes a single local carrier.
type Profile struct {
	Mode, Role, ServerName, ID, Path, CertFile, KeyFile, CAFile string
	// Reality borrows a real site's TLS instead of a certificate: Dest is
	// that site (host:port), and the ends share an X25519 key pair and a
	// short ID.
	Dest, PrivateKey, PublicKey, ShortID string
	Listen, Remote, Local                netip.AddrPort
	Source                               netip.Addr
}
type obj = map[string]any

// Encode renders validated local routes.
func Encode(profiles []Profile, out io.Writer) error {
	return encode(profiles, out, obj{"loglevel": "warning"}, false)
}

// Embedded suppresses the engine's global access log, which may contain user IDs.
func Embedded(p Profile, out io.Writer) error {
	return encode([]Profile{p}, out, obj{"loglevel": "none", "access": "none", "error": "none"}, true)
}

func encode(profiles []Profile, out io.Writer, logs obj, embedded bool) error {
	var inputs, rules []obj
	outputs := []obj{{"tag": "reject", "protocol": "blackhole"}}

	for i := range profiles {
		p := &profiles[i]
		tag := fmt.Sprintf("path-%d", i+1)
		input, output, err := p.Compile(tag)
		if err != nil {
			return fmt.Errorf("profile %d: %w", i+1, err)
		}
		inputs = append(inputs, input)
		if embedded && p.Role == "server" {
			dst := p.Local
			output["settings"] = obj{"redirect": dst.String(), "firewall": []obj{
				{"action": "allow", "network": "tcp", "ip": []string{dst.Addr().String()}, "port": int(dst.Port())},
				{"action": "block"},
			}}
		}
		if embedded && p.Role == "client" {
			settings := obj{"address": p.Remote.Addr().String(), "port": p.Remote.Port(), "id": p.ID, "encryption": "none"}
			if p.Mode == "vision" {
				settings["flow"] = "xtls-rprx-vision"
			}
			output["settings"] = settings
		}
		outputs = append(outputs, output)
		rules = append(rules, obj{"type": "field", "inboundTag": []string{tag}, "network": "tcp", "ip": []string{"127.0.0.1/32"}, "port": "443", "outboundTag": tag + "-out"})
	}
	return json.NewEncoder(out).Encode(obj{"log": logs, "inbounds": inputs, "outbounds": outputs, "routing": obj{"domainStrategy": "AsIs", "rules": rules}})
}

// Compile validates both ends and produces a pinned route.
func (p *Profile) Compile(tag string) (obj, obj, error) {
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
	var reality obj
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
	case "reality":
		if p.Path != "" || !validShortID(p.ShortID) {
			return nil, nil, errors.New("reality needs no path and a short ID of up to 16 hex digits")
		}
		reality = obj{}
		stream["network"], stream["security"], stream["realitySettings"] = "raw", "reality", reality
		delete(stream, "tlsSettings")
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
		if reality != nil {
			dest := p.Dest
			if dest == "" {
				dest = p.ServerName + ":443"
			}
			if p.PrivateKey == "" || p.CertFile != "" {
				return nil, nil, errors.New("reality server needs a private key, not a certificate")
			}
			reality["show"], reality["dest"] = false, dest
			reality["serverNames"], reality["shortIds"] = []string{p.ServerName}, []string{p.ShortID}
			reality["privateKey"] = p.PrivateKey
		} else {
			cert, err := tls.LoadX509KeyPair(p.CertFile, p.KeyFile)
			if err != nil {
				return nil, nil, errors.New("invalid certificate/key pair")
			}
			leaf, err := x509.ParseCertificate(cert.Certificate[0])
			if err != nil || leaf.VerifyHostname(p.ServerName) != nil || time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
				return nil, nil, errors.New("wrong certificate name or validity period")
			}
			tlsSettings["certificates"] = []obj{{"certificateFile": p.CertFile, "keyFile": p.KeyFile, "oneTimeLoading": true}}
		}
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
		if reality != nil {
			if p.PublicKey == "" || p.CAFile != "" {
				return nil, nil, errors.New("reality client needs a public key, not a trust anchor")
			}
			reality["serverName"], reality["fingerprint"] = p.ServerName, "chrome"
			reality["publicKey"], reality["shortId"], reality["spiderX"] = p.PublicKey, p.ShortID, "/"
		} else {
			tlsSettings["serverName"] = p.ServerName
			if p.CAFile != "" {
				pem, err := os.ReadFile(p.CAFile)
				if err != nil || !x509.NewCertPool().AppendCertsFromPEM(pem) {
					return nil, nil, errors.New("invalid trust anchor")
				}
				tlsSettings["certificates"] = []obj{{"certificateFile": p.CAFile, "usage": "verify", "oneTimeLoading": true}}
				tlsSettings["disableSystemRoot"] = true
			}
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

// validShortID reports a reality short ID: up to 16 hexadecimal digits, an
// even number of them.
func validShortID(s string) bool {
	if len(s) > 16 || len(s)%2 != 0 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// FromManaged resolves the local credential paths for a profile.
func FromManaged(name string, p serviceprofile.Profile) (Profile, error) {
	if err := p.Validate(name); err != nil {
		return Profile{}, err
	}
	if p.Mode != "vision" && p.Mode != "xhttp" && p.Mode != "reality" {
		return Profile{}, errors.New("expected carrier profile")
	}
	c := Profile{Mode: p.Mode, Role: p.Role, ID: p.ID, ServerName: p.ServerName, Path: p.Path, Listen: netip.MustParseAddrPort(p.Addr)}
	dir, err := filepath.Abs(serviceprofile.Credentials(name))
	if err != nil {
		return Profile{}, err
	}
	dir += string(filepath.Separator)
	if p.Mode == "reality" {
		sid, err := os.ReadFile(dir + "reality.sid")
		if err != nil {
			return Profile{}, err
		}
		c.ShortID = strings.TrimSpace(string(sid))
		key, err := os.ReadFile(dir + "reality." + map[string]string{"server": "key", "client": "pub"}[p.Role])
		if err != nil {
			return Profile{}, err
		}
		if p.Role == "server" {
			c.Local, c.PrivateKey = netip.MustParseAddrPort(p.Peer), strings.TrimSpace(string(key))
		} else {
			c.Remote, c.PublicKey = netip.MustParseAddrPort(p.Peer), strings.TrimSpace(string(key))
			if p.Source != "" {
				c.Source = netip.MustParseAddr(p.Source)
			}
		}
		return c, nil
	}
	if p.Role == "server" {
		c.Local, c.CertFile, c.KeyFile = netip.MustParseAddrPort(p.Peer), dir+"cert.pem", dir+"key.pem"
	} else {
		if serviceprofile.Fleet() {
			c.CAFile = dir + "ca.pem"
		}
		c.Remote = netip.MustParseAddrPort(p.Peer)
		if p.Source != "" {
			c.Source = netip.MustParseAddr(p.Source)
		}
	}
	return c, nil
}
