//go:build xray

package provision

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/xtls/xray-core/infra/conf/serial"

	"marmot/internal/carrier"
	"marmot/internal/serviceprofile"
)

func TestFleetEmbeddedEngineConfig(t *testing.T) {
	t.Setenv("MARMOT_FLEET_PROFILES", "1")
	for _, m := range []string{"xhttp", "vision"} {
		p := example()
		p.Mode = m
		ls, err := p.compile()
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ls {
			t.Chdir(t.TempDir())
			for name, data := range l.files {
				path := filepath.Join("fleet", name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range l.units {
				v, e := serviceprofile.Load(name)
				if e != nil {
					t.Fatal(e)
				}
				c, e := carrier.FromManaged(name, v)
				if e != nil {
					t.Fatal(e)
				}
				var buf bytes.Buffer
				if e := carrier.Embedded(c, &buf); e != nil {
					t.Fatal(e)
				}
				if _, e := serial.LoadJSONConfig(&buf); e != nil {
					t.Fatal(m, v.Role, e)
				}
			}
		}
	}
}
