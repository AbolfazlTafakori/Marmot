// Command marmot-carrier renders a fixed-destination Xray configuration.
// Read a JSON array from stdin. Output contains credentials, so callers
// should pipe it directly to the helper or use a private file.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"marmot/internal/carrier"
)

type profile = carrier.Profile

func main() {
	if err := dispatch(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func render(in io.Reader, out io.Writer) error {
	profiles, err := decode(in)
	if err != nil {
		return err
	}
	return carrier.Encode(profiles, out)
}
func decode(in io.Reader) ([]profile, error) {
	var profiles []profile
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&profiles); err != nil {
		return nil, errors.New("invalid profile JSON")
	}
	if dec.Decode(new(any)) != io.EOF || len(profiles) == 0 {
		return nil, errors.New("expected one nonempty profile array")
	}
	if len(profiles) > 128 {
		return nil, errors.New("too many profiles")
	}
	for i := range profiles {
		a := profiles[i].Listen
		for j := 0; j < i; j++ {
			b := profiles[j].Listen
			if a.Port() == b.Port() && (a.Addr().Unmap() == b.Addr().Unmap() || a.Addr().IsUnspecified() || b.Addr().IsUnspecified()) {
				return nil, fmt.Errorf("listener conflict between profiles %d and %d", j+1, i+1)
			}
		}
	}
	return profiles, nil
}
