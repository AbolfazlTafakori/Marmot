package serviceprofile

import (
	"strings"
	"testing"
)

func TestNaiveConfig(t *testing.T) {
	server := Profile{Mode: "naive-server", Role: "server", Addr: "0.0.0.0:443", ServerName: "cdn.example.com:443"}
	cfg, err := NaiveConfig(server, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	s := string(cfg)
	if !strings.Contains(s, `"listen": "https://marmot:s3cret@cdn.example.com:443"`) || !strings.Contains(s, `"padding": true`) {
		t.Fatalf("server config: %s", s)
	}
	client := Profile{Mode: "naive-client", Role: "client", Addr: "127.0.0.1:1080", ServerName: "cdn.example.com:443"}
	cfg, err = NaiveConfig(client, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	s = string(cfg)
	if !strings.Contains(s, `"listen": "socks://127.0.0.1:1080"`) || !strings.Contains(s, `"proxy": "https://marmot:s3cret@cdn.example.com:443"`) {
		t.Fatalf("client config: %s", s)
	}
	for _, bad := range []Profile{
		{Mode: "naive-server", Role: "server", Addr: "bad", ServerName: "x:1"},
		{Mode: "naive-client", Role: "client", Addr: "127.0.0.1:1", ServerName: "nohost"},
		{Mode: "naive-server", Role: "server", Addr: "0.0.0.0:1", ServerName: "x:1", Device: "mt0"},
	} {
		if _, err := NaiveConfig(bad, "p"); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
