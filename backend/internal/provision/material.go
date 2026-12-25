package provision

import (
	"archive/tar"
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"time"
)

// Each pair gets an independent trust root. Only public anchors and leaf
// credentials are distributed, never the issuing key.
type issuer struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}
type files map[string][]byte

func issue(parent *issuer, name string) (issuer, files, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return issuer{}, nil, err
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: new(big.Int).SetBytes(randBytes()), Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
	self := issuer{cert, key}
	switch {
	case parent == nil:
		cert.IsCA = true
		cert.KeyUsage |= x509.KeyUsageCertSign
		parent = &self
	case name == "client":
		cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	default:
		cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		cert.DNSNames = []string{"marmot.internal"}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, parent.cert, &key.PublicKey, parent.key)
	if err != nil {
		return issuer{}, nil, err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return issuer{}, nil, err
	}
	return self, files{"cert.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), "key.pem": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})}, nil
}

func randBytes() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }

func credentials(mode string) (files, files, error) {
	a, b := files{}, files{}
	switch mode {
	case "shabdiz-tcp", "shabdiz-udp", "awg", "wireguard":
		first, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		second, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		enc := func(data []byte) []byte { return []byte(base64.StdEncoding.EncodeToString(data)) }
		a["private.key"], a["peer.pub"] = enc(first.Bytes()), enc(second.PublicKey().Bytes())
		b["private.key"], b["peer.pub"] = enc(second.Bytes()), enc(first.PublicKey().Bytes())
		if mode != "awg" && mode != "wireguard" {
			a["token"] = enc(randBytes())
			b["token"] = a["token"]
		}
	case "naive-server", "naive-client":
		a["naive.pass"] = []byte(base64.RawURLEncoding.EncodeToString(randBytes()[:18]))
		b["naive.pass"] = a["naive.pass"]
	case "reality":
		priv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		enc := base64.RawURLEncoding.EncodeToString
		sid := make([]byte, 8)
		if _, err := rand.Read(sid); err != nil {
			return nil, nil, err
		}
		hexID := []byte(hex.EncodeToString(sid))
		a["reality.key"], a["reality.sid"] = []byte(enc(priv.Bytes())), hexID
		b["reality.pub"], b["reality.sid"] = []byte(enc(priv.PublicKey().Bytes())), hexID
	case "handoff", "tun", "direct-tls", "direct-ws", "direct-masque", "openvpn-tcp", "openvpn-udp", "xhttp", "vision", "https", "http2", "masque":
		ca, root, err := issue(nil, "marmot")
		if err != nil {
			return nil, nil, err
		}
		_, a, err = issue(&ca, "client")
		if err != nil {
			return nil, nil, err
		}
		_, b, err = issue(&ca, "server")
		if err != nil {
			return nil, nil, err
		}
		a["ca.pem"], b["ca.pem"] = root["cert.pem"], root["cert.pem"]
		a["peer.pem"], b["peer.pem"] = b["cert.pem"], a["cert.pem"]
	}
	return a, b, nil
}

// Only compiler-generated relative names and regular files are accepted.
func (f files) archive() ([]byte, error) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, data := range f {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
