//go:build !linux

package native

import (
	"errors"
)

func prepare(string) (runner, error) { return nil, errors.New("native links require Linux") }
