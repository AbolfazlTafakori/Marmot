package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/store"
)

func sectionCall(t *testing.T, c *client, method, section, rev string, body any, want int) map[string]any {
	t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, c.f.ts.URL+"/api/v1/config/sections/"+section, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", rev)
	req.Header.Set(csrfHeader, c.csrf)
	resp, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	if resp.StatusCode != want {
		t.Fatalf("%s %s got %d want %d code=%v", method, section, resp.StatusCode, want, v["code"])
	}
	return v
}
func TestSectionListener(t *testing.T) {
	var logs syncBuf
	f := namedFixture(t, "check-01", &logs)
	o := f.login("root", ownerPassword)
	f.addAdmin("reader", ownerPassword, store.RoleViewer)
	v := f.login("reader", ownerPassword)
	orig, _ := os.ReadFile(f.cfgPath)
	rev := config.Version(orig)
	port := freePort(t)
	req := map[string]any{"operation": "create", "transport": "tls", "port": port, "values": map[string]any{"sni": "cdn.example.com"}}
	sectionCall(t, o, "PUT", "listeners", "", req, 428)
	sectionCall(t, o, "PUT", "listeners", "old", req, 409)
	sectionCall(t, v, "PUT", "listeners", rev, req, 403)
	sectionCall(t, o, "POST", "listeners", rev, req, 200)
	after, _ := os.ReadFile(f.cfgPath)
	if !bytes.Equal(orig, after) {
		t.Fatal("preview mutated file")
	}
	for _, p := range []int{22, int(f.userPrt), int(f.node.Config().TransportListen[0].Port)} {
		req["port"] = p
		sectionCall(t, o, "POST", "listeners", rev, req, 422)
	}
	delete(req, "port")
	req["portRange"] = "14000-14002"
	sectionCall(t, o, "POST", "listeners", rev, req, 422)
	req["transport"] = "udp"
	req["portRange"] = "14000-14256"
	sectionCall(t, o, "POST", "listeners", rev, req, 422)
	delete(req, "portRange")
	req["port"] = port
	req["transport"] = "tls"
	req["echName"] = "public.example.com"
	res := sectionCall(t, o, "PUT", "listeners", rev, req, 200)
	id := "tls:" + strconv.Itoa(int(port))
	rev = res["version"].(string)
	raw, _ := os.ReadFile(f.cfgPath)
	if !bytes.Contains(raw, []byte("ech_key")) {
		t.Fatal("key not stored on server")
	}
	for _, cli := range []*client{o, v} {
		response := sectionCall(t, cli, "GET", "listeners", "", nil, 200)
		b, _ := json.Marshal(response)
		if bytes.Contains(b, []byte("ech_key")) || !bytes.Contains(b, []byte(id)) {
			t.Fatal("listener redaction or identity")
		}
		var doc configDocument
		if cli.do("GET", "/api/v1/config", nil, &doc) != 200 || strings.Contains(doc.TOML, "ech_key") {
			t.Fatal("private key in config")
		}
	}
	secret := f.node.Config().TransportListen[1].Options["ech_key"].(string)
	marker := strings.Repeat("3a", 16)
	added := sectionCall(t, o, "PUT", "listeners", rev, map[string]any{"operation": "create", "transport": "udp", "port": freePort(t), "values": map[string]any{"mask": marker, "pad_max": 32}}, 200)
	rev = added["version"].(string)
	forbidden := func(data []byte) {
		if bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte(marker)) {
			t.Fatal("sensitive value disclosed")
		}
	}
	for _, route := range []string{"config", "config/sections/listeners", "peers", "node/status", "audit"} {
		who := v
		if route == "audit" {
			who = o
		}
		var body json.RawMessage
		if who.do("GET", "/api/v1/"+route, nil, &body) != 200 {
			t.Fatal(route)
		}
		forbidden(body)
	}
	forbidden([]byte(logs.String()))
	req["operation"] = "update"
	req["identity"] = "tls:1"
	delete(req, "echName")
	sectionCall(t, o, "PUT", "listeners", rev, req, 409)
	req["identity"] = id
	req["operation"] = "delete"
	sectionCall(t, o, "PUT", "listeners", rev, req, 200)
	if len(f.node.Config().TransportListen) != 2 {
		t.Fatal("delete")
	}
}
func TestLiveAPIWarnings(t *testing.T) {
	a, b := config.Config{}, config.Config{}
	b.API.BasePath = "/new/"
	b.API.RequireTOTP = true
	b.API.AllowIPs = []string{"127.0.0.1"}
	b.API.WebRoot = "new"
	if len(restartOnlyWarnings(&a, &b)) != 0 {
		t.Fatal("live fields marked restart-only")
	}
	b.API.Listen = "127.0.0.1:8000"
	if len(restartOnlyWarnings(&a, &b)) == 0 {
		t.Fatal("missing restart warning")
	}
}
