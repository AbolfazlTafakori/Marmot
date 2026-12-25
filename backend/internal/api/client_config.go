package api

import (
	"crypto/ecdh"
	"encoding/base64"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"

	"marmot/internal/clientexport"
	"marmot/internal/serviceprofile"
)

// clientConfigView is what the panel renders: a downloadable config or a share
// link, plus the filename and a hint for how to show it.
type clientConfigView struct {
	Kind     string `json:"kind"`     // "wireguard" or "vless"
	Filename string `json:"filename"` // suggested download name, empty for a link
	Content  string `json:"content"`  // the .conf text or the vless:// link
}

// unitClientConfig renders a managed endpoint as a stock-client config. Only
// WireGuard/AmneziaWG client units and Reality/Vision/XHTTP server units are
// exportable; Marmot's own Noise transports have no stock client.
func (s *Server) unitClientConfig(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w.Header().Set("Cache-Control", "no-store")
	name := r.PathValue("name")
	u := s.units
	idx := slices.Index(u.names, name)
	if u.dir == "" || idx < 0 {
		writeError(w, 404, "unknown_unit", "client config unavailable")
		return
	}
	name = u.names[idx]
	if _, busy := u.busy.LoadOrStore(name, true); busy {
		writeError(w, 409, "busy", "operation in progress")
		return
	}
	defer u.busy.Delete(name)
	current, err := readProfile(u.dir, name)
	if err != nil {
		writeError(w, 500, "profile_read", "cannot read service profile")
		return
	}
	p := current.Profile
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	if strings.ContainsAny(host, " /?#@\r\n\t") {
		writeError(w, 400, "bad_host", "invalid host")
		return
	}
	view, err := buildClientConfig(name, p, host)
	if err != nil {
		writeError(w, 400, "not_exportable", err.Error())
		return
	}
	s.audit(r, a, "unit.client_config", name)
	writeJSON(w, 200, view)
}

func credFile(name, file string) (string, error) {
	root, err := os.OpenRoot(serviceprofile.Credentials(name))
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(file)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, 128)
	n, _ := f.Read(b)
	return strings.TrimSpace(string(b[:n])), nil
}

func buildClientConfig(name string, p serviceprofile.Profile, host string) (clientConfigView, error) {
	switch serviceprofile.FamilyFor(p.Mode) {
	case serviceprofile.AWG:
		return wireGuardExport(name, p, host)
	case serviceprofile.Carrier:
		return vlessExport(name, p, host)
	}
	return clientConfigView{}, errExport("this unit has no stock-client config")
}

type exportErr string

func (e exportErr) Error() string { return string(e) }
func errExport(s string) error    { return exportErr(s) }

func wireGuardExport(name string, p serviceprofile.Profile, host string) (clientConfigView, error) {
	if p.Role != "client" {
		return clientConfigView{}, errExport("export a WireGuard client unit, not the server")
	}
	priv, err := credFile(name, "private.key")
	if err != nil {
		return clientConfigView{}, errExport("missing WireGuard key")
	}
	pub, err := credFile(name, "peer.pub")
	if err != nil {
		return clientConfigView{}, errExport("missing peer key")
	}
	in := clientexport.WGInput{
		PrivateKey: priv, PeerPublicKey: pub,
		Address: p.Local, Endpoint: p.Addr, MTU: p.MTU, Keepalive: p.Keepalive,
	}
	if host != "" {
		if _, e := netip.ParseAddrPort(host); e == nil {
			in.Endpoint = host
		}
	}
	if p.PSK {
		if psk, err := credFile(name, "preshared.key"); err == nil {
			in.PresharedKey = psk
		}
	}
	if p.Mode == "awg" && p.Obfuscation != "" {
		awg := serviceprofile.DeriveAWG(p.Obfuscation)
		in.AWG = &awg
	}
	return clientConfigView{Kind: "wireguard", Filename: name + ".conf", Content: clientexport.WireGuardConfig(in)}, nil
}

func vlessExport(name string, p serviceprofile.Profile, host string) (clientConfigView, error) {
	if p.Role != "server" {
		return clientConfigView{}, errExport("export a Reality/Vision/XHTTP server unit")
	}
	ap, err := netip.ParseAddrPort(p.Addr)
	if err != nil {
		return clientConfigView{}, errExport("invalid listen address")
	}
	in := clientexport.VLESSInput{Mode: p.Mode, UUID: p.ID, SNI: p.ServerName, Path: p.Path, Port: ap.Port(), Label: name}
	in.Host = host
	if in.Host == "" {
		in.Host = p.ServerName
	}
	if p.Mode == "reality" {
		sid, err := credFile(name, "reality.sid")
		if err != nil {
			return clientConfigView{}, errExport("missing reality short id")
		}
		pbk, err := realityPublic(name)
		if err != nil {
			return clientConfigView{}, errExport("missing reality key")
		}
		in.ShortID, in.PublicKey = sid, pbk
	}
	link := clientexport.VLESSLink(in)
	if link == "" {
		return clientConfigView{}, errExport("unsupported carrier mode")
	}
	return clientConfigView{Kind: "vless", Content: link}, nil
}

// realityPublic returns the server's Reality public key for the share link. A
// server unit stores the private key; the client's public key is derived from
// it, or read directly when the unit already holds it.
func realityPublic(name string) (string, error) {
	if pub, err := credFile(name, "reality.pub"); err == nil && pub != "" {
		return pub, nil
	}
	priv, err := credFile(name, "reality.key")
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(priv)
	if err != nil {
		return "", err
	}
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}
