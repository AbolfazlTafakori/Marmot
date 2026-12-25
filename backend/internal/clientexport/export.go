// Package clientexport renders a managed endpoint as a configuration a stock
// client understands: a WireGuard/AmneziaWG .conf, or a VLESS share link for
// Reality, Vision and XHTTP. It only formats already-resolved inputs; reading
// credentials and deriving keys is the caller's job, so these stay pure and
// testable. Marmot's own Noise transports have no stock client and are not
// exported here.
package clientexport

import (
	"fmt"
	"net/url"
	"strings"

	"marmot/internal/serviceprofile"
)

// WGInput is a resolved WireGuard/AmneziaWG client endpoint.
type WGInput struct {
	PrivateKey    string // base64, the client's own
	PeerPublicKey string // base64, the server's
	PresharedKey  string // base64, optional
	Address       string // the client's tunnel address, e.g. 10.0.0.2
	Endpoint      string // the server's public host:port
	AllowedIPs    string // routes, e.g. "0.0.0.0/0, ::/0"
	DNS           string // optional
	MTU           int
	Keepalive     int
	AWG           *serviceprofile.AWGParams // nil for plain WireGuard
}

// WireGuardConfig renders the INI a stock WireGuard or AmneziaWG app imports.
func WireGuardConfig(in WGInput) string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", in.PrivateKey)
	fmt.Fprintf(&b, "Address = %s\n", in.Address)
	if in.DNS != "" {
		fmt.Fprintf(&b, "DNS = %s\n", in.DNS)
	}
	if in.MTU > 0 {
		fmt.Fprintf(&b, "MTU = %d\n", in.MTU)
	}
	if a := in.AWG; a != nil {
		fmt.Fprintf(&b, "Jc = %d\nJmin = %d\nJmax = %d\nS1 = %d\nS2 = %d\n", a.Jc, a.Jmin, a.Jmax, a.S1, a.S2)
		for i, v := range a.H {
			fmt.Fprintf(&b, "H%d = %d\n", i+1, v)
		}
	}
	b.WriteString("\n[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", in.PeerPublicKey)
	if in.PresharedKey != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", in.PresharedKey)
	}
	allowed := in.AllowedIPs
	if allowed == "" {
		allowed = "0.0.0.0/0, ::/0"
	}
	fmt.Fprintf(&b, "AllowedIPs = %s\n", allowed)
	fmt.Fprintf(&b, "Endpoint = %s\n", in.Endpoint)
	keep := in.Keepalive
	if keep == 0 {
		keep = 25
	}
	fmt.Fprintf(&b, "PersistentKeepalive = %d\n", keep)
	return b.String()
}

// VLESSInput is a resolved VLESS endpoint. Mode is reality, vision or xhttp.
type VLESSInput struct {
	Mode, UUID, Host, SNI, Path string
	Port                        uint16
	PublicKey, ShortID          string // reality only
	Label                       string
}

// VLESSLink renders the vless:// share link a stock client imports. It mirrors
// the stream Marmot's embedded Xray serves for each carrier mode.
func VLESSLink(in VLESSInput) string {
	q := url.Values{}
	q.Set("encryption", "none")
	q.Set("fp", "chrome")
	q.Set("sni", in.SNI)
	switch in.Mode {
	case "reality":
		q.Set("security", "reality")
		q.Set("type", "tcp")
		q.Set("flow", "xtls-rprx-vision")
		q.Set("pbk", in.PublicKey)
		q.Set("sid", in.ShortID)
	case "vision":
		q.Set("security", "tls")
		q.Set("type", "tcp")
		q.Set("flow", "xtls-rprx-vision")
	case "xhttp":
		q.Set("security", "tls")
		q.Set("type", "xhttp")
		q.Set("alpn", "h2")
		q.Set("path", in.Path)
		q.Set("host", in.SNI)
		q.Set("mode", "stream-up")
	default:
		return ""
	}
	u := url.URL{
		Scheme:   "vless",
		User:     url.User(in.UUID),
		Host:     fmt.Sprintf("%s:%d", in.Host, in.Port),
		RawQuery: q.Encode(),
		Fragment: in.Label,
	}
	return u.String()
}

// Subscription is the base64 body a stock client's subscription URL returns:
// one share link per line. Order is preserved so the list stays stable.
func Subscription(links []string) string {
	return strings.Join(links, "\n")
}
