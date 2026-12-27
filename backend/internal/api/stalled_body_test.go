package api

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
)

// stallBody opens a request whose body never completes.
func stallBody(t *testing.T, c *client, method, path string) net.Conn {
	t.Helper()
	u, _ := url.Parse(c.f.ts.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	var ck []string
	for _, x := range c.hc.Jar.Cookies(u) {
		ck = append(ck, x.Name+"="+x.Value)
	}
	_, _ = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nCookie: %s\r\n%s: %s\r\nContent-Type: application/json\r\nContent-Length: 50\r\n\r\n{", method, path, u.Host, strings.Join(ck, "; "), csrfHeader, c.csrf)
	time.Sleep(400 * time.Millisecond)
	return conn
}

func TestStalledBodyDoesNotDelayAccessRevert(t *testing.T) {
	f := newFixture(t)
	f.srv.accessWindow = 1500 * time.Millisecond
	o := f.login("root", ownerPassword)
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error { c.API.AllowIPs = []string{"127.0.0.1"}; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/recovery", "/api/v1/node/restart"} {
		defer func(c net.Conn) { _ = c.Close() }(stallBody(t, o, "POST", path))
	}
	for end := time.Now().Add(4 * time.Second); len(f.node.Config().API.AllowIPs) != 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("an unfinished request holds back the automatic revert")
		}
	}
}

func TestStalledBodyDoesNotBlockRestarts(t *testing.T) {
	a, _, o, p, _ := sharedFixtures(t)
	r, _ := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if _, status := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "apply", Token: r.Token}); status != 200 {
		t.Fatal(status)
	}
	root := a.login("root", ownerPassword)
	defer func(c net.Conn) { _ = c.Close() }(stallBody(t, root, "PUT", "/api/v1/tunnels/"+p.ID+"/restart"))
	done := make(chan struct{})
	go func() { a.srv.restarts.mu.Lock(); a.srv.restarts.mu.Unlock(); close(done) }() //nolint:staticcheck // only the wait matters
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("an unfinished request holds the restart lock")
	}
}
