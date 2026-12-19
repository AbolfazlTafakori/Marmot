package native

import (
	"context"
	"errors"

	"marmot/internal/serviceprofile"
)

func run(ctx context.Context, name string, ready func()) error {
	p, err := serviceprofile.Load(name)
	if err != nil {
		return err
	}
	if p.Mode != "awg" {
		return errors.New("unsupported native link mode")
	}
	d, err := OpenAWG(name, p)
	if err != nil {
		return err
	}
	defer d.Close()
	ready()
	select {
	case <-ctx.Done():
		return nil
	case <-d.Wait():
		return errors.New("AWG stopped unexpectedly")
	}
}
