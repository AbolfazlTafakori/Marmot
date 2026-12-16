package httpx

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net/http"
	"time"

	"marmot/internal/transport"
)

var nginxVersions = []string{
	"1.18.0",
	"1.20.2",
	"1.22.1",
	"1.24.0",
	"1.26.2",
	"1.26.3",
}

// Decoy answers non-tunnel HTTP requests with a deterministic per-seed nginx
// identity so active probes cannot enumerate a fleet from a single static
// response (ADR-0020). A nil Decoy falls back to http.NotFound.
type Decoy struct {
	serverHeader string
	lastModified string
	etag         string
	serveIndex   bool
	indexHTML    []byte
	notFoundHTML []byte
}

// NewDecoy builds a Decoy from listener options ("decoy" = "nginx"|"none",
// "decoy_seed" = string, "decoy_index" = bool). Returns nil when decoy is
// "none".
func NewDecoy(opts map[string]any) (*Decoy, error) {
	mode, err := transport.StringOption(opts, "decoy", "nginx")
	if err != nil {
		return nil, err
	}
	switch mode {
	case "none":
		return nil, nil
	case "nginx":
	default:
		return nil, fmt.Errorf("httpx: unknown decoy mode %q", mode)
	}
	serveIndex, err := transport.BoolOption(opts, "decoy_index", false)
	if err != nil {
		return nil, err
	}
	seed, err := transport.StringOption(opts, "decoy_seed", "")
	if err != nil {
		return nil, err
	}
	var sum [32]byte
	if seed != "" {
		sum = sha256.Sum256([]byte("marmot-decoy-v1:" + seed))
	} else {
		var rnd [16]byte
		_, _ = rand.Read(rnd[:])
		sum = sha256.Sum256(rnd[:])
	}
	d := buildNginxDecoy(sum)
	d.serveIndex = serveIndex
	return d, nil
}

func buildNginxDecoy(sum [32]byte) *Decoy {
	ver := nginxVersions[int(sum[0])%len(nginxVersions)]
	showTokens := sum[1]%2 == 0
	serverHdr := "nginx"
	footer := "nginx"
	if showTokens {
		serverHdr = "nginx/" + ver
		footer = serverHdr
	}

	// Pick a deterministic Last-Modified timestamp in 2023-2025.
	secs := int64(binary.BigEndian.Uint32(sum[2:6]) % (365 * 24 * 3600))
	mtime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(secs) * time.Second)
	etag := fmt.Sprintf(`"%x-%x"`, mtime.Unix(), 612+int(sum[6]%64))

	indexHTML := `<!DOCTYPE html>
<html>
<head>
<title>Welcome to nginx!</title>
<style>
html { color-scheme: light dark; }
body { width: 35em; margin: 0 auto; font-family: Tahoma, Verdana, Arial, sans-serif; }
</style>
</head>
<body>
<h1>Welcome to nginx!</h1>
<p>If you see this page, the nginx web server is successfully installed and
working. Further configuration is required.</p>
<p><em>Thank you for using nginx.</em></p>
</body>
</html>
`

	notFoundHTML := fmt.Sprintf(`<html>
<head><title>404 Not Found</title></head>
<body>
<center><h1>404 Not Found</h1></center>
<hr><center>%s</center>
</body>
</html>
`, footer)

	return &Decoy{
		serverHeader: serverHdr,
		lastModified: mtime.Format(http.TimeFormat),
		etag:         etag,
		indexHTML:    []byte(indexHTML),
		notFoundHTML: []byte(notFoundHTML),
	}
}

// ServeHTTP writes the decoy response for an unmatched HTTP request.
func (d *Decoy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if d == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Server", d.serverHeader)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if d.serveIndex && (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
		w.Header().Set("Last-Modified", d.lastModified)
		w.Header().Set("ETag", d.etag)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(d.indexHTML)
		}
		return
	}
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(d.notFoundHTML)
	}
}
