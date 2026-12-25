//go:build xray && linux

package native

import (
	"bytes"
	"context"
	"errors"
	"io"

	_ "github.com/xtls/xray-core/app/dispatcher"
	_ "github.com/xtls/xray-core/app/proxyman/inbound"
	_ "github.com/xtls/xray-core/app/proxyman/outbound"
	_ "github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"
	"github.com/xtls/xray-core/proxy"
	_ "github.com/xtls/xray-core/proxy/dokodemo"
	_ "github.com/xtls/xray-core/proxy/freedom"
	_ "github.com/xtls/xray-core/proxy/vless/inbound"
	_ "github.com/xtls/xray-core/proxy/vless/outbound"
	_ "github.com/xtls/xray-core/transport/internet/raw"
	_ "github.com/xtls/xray-core/transport/internet/reality"
	_ "github.com/xtls/xray-core/transport/internet/splithttp"
	_ "github.com/xtls/xray-core/transport/internet/tls"

	"marmot/internal/carrier"
	"marmot/internal/serviceprofile"
)

// Build through scripts/embedded_xray.py. Refuse an unpatched engine.
const _ = proxy.MarmotFilterSynchronized

const embeddedCarrier = true

func runCarrier(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	cfg, err := carrier.FromManaged(name, p)
	if err != nil {
		return err
	}
	engine, err := openCarrier(cfg)
	if err != nil {
		return err
	}
	ready()
	<-ctx.Done()
	return engine.Close()
}

// Only typed fixed-destination profiles can reach the embedded engine.
// Keep library diagnostics containing credentials away from the daemon log.
func openCarrier(p carrier.Profile) (io.Closer, error) {
	var buf bytes.Buffer
	if err := carrier.Embedded(p, &buf); err != nil {
		return nil, err
	}
	cfg, err := serial.LoadJSONConfig(&buf)
	if err != nil {
		return nil, errors.New("invalid embedded carrier configuration")
	}
	engine, err := core.New(cfg)
	if err != nil {
		return nil, errors.New("cannot initialize embedded carrier")
	}
	if err := engine.Start(); err != nil {
		_ = engine.Close()
		return nil, errors.New("cannot start embedded carrier")
	}
	return engine, nil
}
