package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/acme"

	"marmot/internal/entryfailover"
)

const stageDirectory = "https://acme-staging-v02.api.letsencrypt.org/directory"
const liveDirectory = "https://acme-v02.api.letsencrypt.org/directory"

type certificateIssuer struct {
	directory   string
	folder      string
	httpAddress string
	roots       *x509.CertPool
	retryAt     *time.Time
}

func (e certificateIssuer) account() (*ecdsa.PrivateKey, error) {
	file := filepath.Join(e.folder, "account.key")
	b, err := os.ReadFile(file)
	if err == nil {
		return x509.ParseECPrivateKey(b)
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return key, writeFileAtomic(file, raw)
}
func (e certificateIssuer) present(ctx context.Context, c *acme.Client, r certPlan, token string) (func(), error) {
	if r.Method == "dns-01" {
		txt, err := c.DNS01ChallengeRecord(token)
		if err != nil {
			return nil, err
		}
		return entryfailover.PresentTXT(ctx, r.Zone, filepath.Join(e.folder, "cloudflare.token"), "_acme-challenge."+r.Domain, txt)
	}
	body, err := c.HTTP01ChallengeResponse(token)
	if err != nil {
		return nil, err
	}
	route := c.HTTP01ChallengePath(token)
	ln, err := net.Listen("tcp", e.httpAddress)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8192, Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		host := strings.TrimSuffix(q.Host, ":80")
		if q.Method != http.MethodGet || q.URL.Path != route || q.URL.RawQuery != "" || !strings.EqualFold(host, r.Domain) {
			http.NotFound(w, q)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(body))
	})}
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(ln) }()
	return func() { _ = srv.Close(); _ = ln.Close(); <-done }, nil
}
func (e certificateIssuer) validate(ctx context.Context, c *acme.Client, r certPlan, uri string) error {
	a, err := c.GetAuthorization(ctx, uri)
	if err != nil {
		return err
	}
	if a.Status == acme.StatusValid {
		return nil
	}
	for _, ch := range a.Challenges {
		if ch.Type != r.Method {
			continue
		}
		cleanup, err := e.present(ctx, c, r, ch.Token)
		if err != nil {
			return err
		}
		return func() error {
			defer cleanup()
			if _, err = c.Accept(ctx, ch); err != nil {
				return err
			}
			_, err = c.WaitAuthorization(ctx, uri)
			return err
		}()
	}
	return errors.New("challenge unavailable")
}
func (e certificateIssuer) problem(err error, fallback string) string {
	if wait, limited := acme.RateLimit(err); limited {
		if e.retryAt != nil {
			*e.retryAt = time.Now().Add(max(time.Hour, wait))
		}
		return "rate_limited"
	}
	return fallback
}

func (e certificateIssuer) obtain(ctx context.Context, r certPlan, stage bool) ([]byte, time.Time, string) {
	zero := time.Time{}
	key, err := e.account()
	if err != nil {
		return nil, zero, "account"
	}
	c := &acme.Client{DirectoryURL: e.directory, Key: key, HTTPClient: &http.Client{Timeout: 20 * time.Second}}
	if _, err = c.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, zero, e.problem(err, "issuer")
	}
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(r.Domain))
	if err != nil {
		return nil, zero, e.problem(err, "order")
	}
	for _, uri := range order.AuthzURLs {
		if err = e.validate(ctx, c, r, uri); err != nil {
			return nil, zero, e.problem(err, "challenge")
		}
	}
	if _, err = c.WaitOrder(ctx, order.URI); err != nil {
		return nil, zero, e.problem(err, "order")
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, zero, "key"
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{r.Domain}}, priv)
	if err != nil {
		return nil, zero, "key"
	}
	chain, _, err := c.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil || len(chain) == 0 {
		return nil, zero, e.problem(err, "issuance")
	}
	pool := x509.NewCertPool()
	var data []byte
	for i, der := range chain {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, zero, "invalid_certificate"
		}
		if i > 0 {
			pool.AddCert(cert)
		}
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	raw, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, zero, "key"
	}
	data = append(data, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw})...)
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, zero, "invalid_certificate"
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.VerifyHostname(r.Domain) != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return nil, zero, "invalid_certificate"
	}
	if !stage {
		if _, err = leaf.Verify(x509.VerifyOptions{DNSName: r.Domain, Intermediates: pool, Roots: e.roots}); err != nil {
			return nil, zero, "invalid_certificate"
		}
	}
	return data, leaf.NotAfter, ""
}
