package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/link"
)

const linkUsage = `usage: marmot link <subcommand> [flags]

subcommands:
  apply  [-config FILE] [-key FILE] <marmot://pair...>   apply a signed pairing link and print return link
  create [-config FILE] -name ID [-mode reverse|bidir|multihop|smartexit] [-stack allweather|maxspeed|stealth|cdn] [-host IP] [-ports 443,8443]
`

func cmdLink(args []string, out io.Writer) error {
	if len(args) == 0 {
		return usageError(linkUsage)
	}
	switch args[0] {
	case "apply":
		return cmdLinkApply(args[1:], out)
	case "create":
		return cmdLinkCreate(args[1:], out)
	default:
		return fmt.Errorf("unknown link subcommand %q\n%s", args[0], linkUsage)
	}
}

func cmdLinkApply(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("link apply", flag.ContinueOnError)
	cfgPath := fs.String("config", "/etc/marmot/marmot.toml", "configuration file")
	keyPath := fs.String("key", "/etc/marmot/identity.key", "identity key file")
	dataDir := fs.String("data", "/var/lib/marmot", "panel data directory")
	webRoot := fs.String("web", "/usr/share/marmot/web", "panel static web root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("pass exactly one 'marmot://pair...' URI")
	}

	env, err := link.ParseURI(fs.Arg(0))
	if err != nil {
		return err
	}

	var cfg config.Config
	switch loaded, err := config.LoadFile(*cfgPath); {
	case err == nil:
		cfg = *loaded.Config
	case !errors.Is(err, os.ErrNotExist):
		// Writing a new file over it would drop its peers and tunnels.
		return fmt.Errorf("%s is left as it is, repair it first: %w", *cfgPath, err)
	default:
		nodeID := env.TargetID
		if nodeID == "" || nodeID == env.InitiatorID {
			nodeID = "remote-peer-01"
		}
		cfg.Node.ID = nodeID
		cfg.Node.IdentityKeyFile = *keyPath
		cfg.API.Listen = "0.0.0.0:7443"
		cfg.API.DataDir = *dataDir
		if st, err := os.Stat(*webRoot); err == nil && st.IsDir() {
			cfg.API.WebRoot = *webRoot
		}
		cfg.ApplyDefaults()
	}
	if cfg.Node.IdentityKeyFile == "" {
		cfg.Node.IdentityKeyFile = *keyPath
	}

	_ = os.MkdirAll(filepath.Dir(cfg.Node.IdentityKeyFile), 0o750)
	id, err := crypto.LoadIdentity(cfg.Node.IdentityKeyFile)
	if err != nil {
		id, err = crypto.GenerateIdentity()
		if err != nil {
			return err
		}
		if err := id.SaveIdentity(cfg.Node.IdentityKeyFile); err != nil {
			return err
		}
	}

	if err := link.ApplyEnvelope(&cfg, env); err != nil {
		return err
	}
	if err := writeConfigFileAtomically(*cfgPath, &cfg); err != nil {
		return err
	}

	fmt.Fprintf(out, "Imported peer %s on %s (%s)\nWrote %s\n", env.InitiatorID, cfg.Node.ID, env.Topology, *cfgPath)
	if !env.IsReply && env.Topology != "reverse_ack" {
		replyURI, err := link.ExportReplyLink(&cfg, id.PublicKey(), id.Sign, env)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Complete symmetric pairing on %s by running:\nsudo marmot link apply '%s'\n", env.InitiatorID, replyURI)
	}
	return nil
}

func cmdLinkCreate(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("link create", flag.ContinueOnError)
	cfgPath := fs.String("config", "/etc/marmot/marmot.toml", "configuration file")
	name := fs.String("name", "kharej-01", "tunnel / remote peer ID")
	mode := fs.String("mode", "reverse", "topology: reverse | bidir | multihop | smartexit")
	stack := fs.String("stack", "allweather", "stack preset: allweather | maxspeed | stealth | cdn")
	host := fs.String("host", "", "this node's reachable public IP")
	remoteHost := fs.String("remote", "", "remote peer IP (optional; empty for reverse)")
	portsStr := fs.String("ports", "443,8443", "comma-separated user ports")
	proxyV2 := fs.Bool("proxy-v2", true, "enable PROXY protocol v2")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.LoadFile(*cfgPath)
	if err != nil {
		return err
	}
	id, err := crypto.LoadIdentity(loaded.Config.Node.IdentityKeyFile)
	if err != nil {
		return err
	}

	var ports []link.PortMapping
	for _, part := range strings.Split(*portsStr, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return fmt.Errorf("invalid port %q", p)
		}
		ports = append(ports, link.PortMapping{Port: uint16(n), TargetPort: uint16(n)})
	}

	cfg := *loaded.Config
	uri, err := link.BuildTunnel(&cfg, id.PublicKey(), id.Sign, link.TunnelSpec{
		Name:       *name,
		Topology:   *mode,
		Preset:     *stack,
		PublicHost: *host,
		RemoteHost: *remoteHost,
		Ports:      ports,
		ProxyV2:    *proxyV2,
	})
	if err != nil {
		return err
	}
	if err := writeConfigFileAtomically(*cfgPath, &cfg); err != nil {
		return err
	}
	fmt.Fprintf(out, "Step 1/2 — Run on %s (valid 10m, one-time):\nsudo marmot link apply '%s'\n", *name, uri)
	return nil
}

func writeConfigFileAtomically(path string, cfg *config.Config) error {
	raw, err := config.Marshal(cfg)
	if err != nil {
		return err
	}
	if _, err := config.Parse(raw); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return replaceFile(path, raw)
}
