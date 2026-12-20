//go:build linux && !xray

package native

import (
	"context"
	"errors"

	"marmot/internal/serviceprofile"
)

const embeddedCarrier = false

func runCarrier(context.Context, string, serviceprofile.Profile, func()) error {
	return errors.New("embedded XHTTP and Vision require a build via scripts/embedded_xray.py")
}
