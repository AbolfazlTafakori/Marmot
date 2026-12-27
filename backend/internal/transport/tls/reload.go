package tls

import (
	stdtls "crypto/tls"
	"crypto/x509"
	"os"
	"strings"
	"sync"
	"time"
)

// ReloadPair reads both halves from the same atomic bundle for managed files.
func ReloadPair(cert, key string, initial stdtls.Certificate) func(*stdtls.ClientHelloInfo) (*stdtls.Certificate, error) {
	var mu sync.Mutex
	last := &initial
	var checked time.Time
	return func(_ *stdtls.ClientHelloInfo) (*stdtls.Certificate, error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(checked) < time.Second {
			return last, nil
		}
		checked = time.Now()
		var c stdtls.Certificate
		var err error
		if cert == key && strings.HasSuffix(cert, ".pem") {
			var data []byte
			data, err = os.ReadFile(cert)
			if err == nil {
				c, err = stdtls.X509KeyPair(data, data)
			}
		} else {
			c, err = stdtls.LoadX509KeyPair(cert, key)
		}
		if err == nil {
			leaf, e := x509.ParseCertificate(c.Certificate[0])
			if e == nil && checked.After(leaf.NotBefore) && checked.Before(leaf.NotAfter) {
				last = &c
			}
		}
		return last, nil
	}
}
