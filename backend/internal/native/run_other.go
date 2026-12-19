//go:build !linux

package native

import (
	"context"
	"errors"
)

func run(context.Context, string, func()) error { return errors.New("native links require Linux") }
