package main

import (
	"flag"
	"fmt"
	"io"

	mtls "marmot/internal/transport/tls"
)

// cmdECHKeygen generates an Encrypted ClientHello key pair. The server keeps
// ech_key and sets ech on its tls listener; dialers set ech. The public_name
// is the cover name shown in the clear instead of the real server name.
func cmdECHKeygen(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ech-keygen", flag.ContinueOnError)
	name := fs.String("name", "", "public (cover) name shown on the wire, e.g. www.example.com")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" {
		return usageError("usage: marmot ech-keygen -name COVER_NAME")
	}
	list, key, err := mtls.GenerateECHKey(*name)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "# tls listener options (server):\n")
	fmt.Fprintf(out, "ech = %q\n", list)
	fmt.Fprintf(out, "ech_key = %q\n\n", key)
	fmt.Fprintf(out, "# tls endpoint option (dialers), also carried by join tokens:\n")
	fmt.Fprintf(out, "ech = %q\n", list)
	return nil
}
