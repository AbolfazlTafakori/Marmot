//go:build !linux

package native

import (
	"errors"

	"marmot/internal/serviceprofile"
)

func kernelRunner(string, string, serviceprofile.Profile) (runner, error) {
	return nil, errors.New("kernel links require Linux")
}

func prepare(string) (runner, error) { return nil, errors.New("native links require Linux") }
