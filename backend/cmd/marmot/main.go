// Command marmot runs a Marmot node and provides key and config tooling.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/generation"

	_ "marmot/internal/transport/cover"
	_ "marmot/internal/transport/dns"
	_ "marmot/internal/transport/grpc"
	_ "marmot/internal/transport/https"
	_ "marmot/internal/transport/kcp"
	_ "marmot/internal/transport/masque"
	_ "marmot/internal/transport/quic"
	_ "marmot/internal/transport/rawip"
	_ "marmot/internal/transport/ssh"
	_ "marmot/internal/transport/tcp"
	_ "marmot/internal/transport/tls"
	_ "marmot/internal/transport/udp"
	_ "marmot/internal/transport/ws"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: marmot <command> [flags]

commands:
  run     -config FILE      run the node
  check   -config FILE      validate a configuration and exit
  keygen  -out FILE         create an identity key and print its public key
  pubkey  -key FILE         print the public key of an identity key
  ech-keygen -name NAME     generate an Encrypted ClientHello key for the tls transport
  admin   SUBCOMMAND        manage panel administrators (create, passwd, list, reset-totp)
  doctor  -config FILE      probe configured peers and rank transports
  link    SUBCOMMAND        create or apply a marmot:// pairing link (create, apply)
  setup   -config FILE      interactive two-server configuration wizard
  drain   STATE_DIR         reserve an idle fleet node for maintenance
  backup  -out FILE         save config, identity and panel data, encrypted
  restore -in FILE          put a backup back; -list, -root DIR, -force
  health  -config FILE      exit 0 if the running node is ready (container health check)
  update  [-restart SVC]    install the latest signed release; -check, -rollback
  sign-release -dir DIR     sign the files of a release (for publishers)
  version                   print the version
`

func main() {
	if err := dispatch(os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, errRestartRequested) {
			os.Exit(75)
		}
		fmt.Fprintln(os.Stderr, "marmot:", err)
		os.Exit(1)
	}
}

// usageError is the help text, returned when the command line is wrong.
type usageError string

func (u usageError) Error() string { return string(u) }

func dispatch(args []string, out io.Writer) error {
	if len(args) == 0 {
		return usageError(usage)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "run":
		return cmdRun(rest)
	case "check":
		return cmdCheck(rest, out)
	case "keygen":
		return cmdKeygen(rest, out)
	case "pubkey":
		return cmdPubkey(rest, out)
	case "ech-keygen":
		return cmdECHKeygen(rest, out)
	case "admin":
		return cmdAdmin(rest, os.Stdin, out)
	case "doctor":
		return cmdDoctor(rest, out)
	case "link":
		return cmdLink(rest, out)
	case "setup":
		return cmdSetup(rest, os.Stdin, out)
	case "generation":
		return generation.Command(rest)
	case "backup":
		return cmdBackup(rest, os.Stdin, out)
	case "restore":
		return cmdRestore(rest, os.Stdin, out)
	case "drain":
		return cmdDrain(rest)
	case "health":
		return cmdHealth(rest, out)
	case "panel-update":
		if len(rest) != 0 {
			return errors.New("invalid request")
		}
		return panelHelper()
	case "update":
		return cmdUpdate(rest, out)
	case "sign-release":
		return cmdSignRelease(rest, out)
	case "version":
		fmt.Fprintln(out, version)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
}

func configFlag(name string, args []string) (string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	path := fs.String("config", "/etc/marmot/marmot.toml", "configuration file")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	return *path, nil
}

func cmdCheck(args []string, out io.Writer) error {
	path, err := configFlag("check", args)
	if err != nil {
		return err
	}
	l, err := config.LoadFile(path)
	if err != nil {
		return err
	}
	for _, w := range l.Warnings {
		fmt.Fprintln(out, "warning:", w)
	}
	fmt.Fprintf(out, "%s: ok (version %s)\n", path, l.Version)
	return nil
}

func cmdKeygen(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	path := fs.String("out", "/etc/marmot/identity.key", "where to write the identity key")
	if err := fs.Parse(args); err != nil {
		return err
	}
	id, err := crypto.GenerateIdentity()
	if err != nil {
		return err
	}
	if err := id.SaveIdentity(*path); err != nil {
		return err
	}
	fmt.Fprintln(out, config.FormatPublicKey(id.PublicKey()))
	return nil
}

func cmdPubkey(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("pubkey", flag.ContinueOnError)
	path := fs.String("key", "/etc/marmot/identity.key", "identity key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	id, err := crypto.LoadIdentity(*path)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, config.FormatPublicKey(id.PublicKey()))
	return nil
}
