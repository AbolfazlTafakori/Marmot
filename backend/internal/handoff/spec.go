// Package handoff defines the private, per-operation entry relay contract.
package handoff

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
)

// Spec is delivered over the pinned SSH connection, never through the panel.
type Spec struct {
	Token                string
	CA, Certificate, Key []byte
	Listen               string
	Targets              []string
}

// TLS limits trust to the temporary authority issued for this removal.
func (s Spec) TLS() (*tls.Config, error) {
	pair, err := tls.X509KeyPair(s.Certificate, s.Key)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(s.CA) {
		return nil, errors.New("invalid handoff authority")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}
	if s.Listen != "" {
		cfg.ClientCAs = roots
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	} else {
		cfg.RootCAs = roots
		cfg.ServerName = "marmot.internal"
	}
	return cfg, nil
}
