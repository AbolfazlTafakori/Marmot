package main

import (
	"io"
	"testing"

	"marmot/internal/serviceprofile"
)

func TestManagedCarrier(t *testing.T) {
	const name = "marmot-carrier@edge"
	p := serviceprofile.Profile{Mode: "xhttp", Role: "client", Addr: "127.0.0.1:8000", Peer: "192.0.2.1:443", ServerName: "example.org", ID: "a1234567-0000-4040-8040-a12345678901", Path: "/example"}
	for _, mode := range []string{"xhttp", "vision"} {
		p.Mode = mode
		if mode == "vision" {
			p.Path = ""
		}
		in, err := managedInput(name, p)
		if err != nil {
			t.Fatal(err)
		}
		if err := render(in, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
}
