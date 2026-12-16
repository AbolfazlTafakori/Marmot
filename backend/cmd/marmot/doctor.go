package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/doctor"
)

func cmdDoctor(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfgPath := fs.String("config", "/etc/marmot/marmot.toml", "configuration file")
	peerFilter := fs.String("peer", "", "probe only this peer id")
	trFilter := fs.String("transport", "", "probe only this transport")
	timeout := fs.Duration("timeout", 5*time.Second, "per-candidate dial timeout")
	probeDur := fs.Duration("probe", 800*time.Millisecond, "in-session probe duration")
	fixSysctl := fs.Bool("fix", false, "apply recommended Linux kernel sysctl tuning")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	sysctls := doctor.TuneKernel(*fixSysctl)

	loaded, err := config.LoadFile(*cfgPath)
	if err != nil {
		if *fixSysctl {
			return writeDoctorOutputs(out, *asJSON, nil, nil, nil, sysctls)
		}
		return err
	}
	id, err := crypto.LoadIdentity(loaded.Config.Node.IdentityKeyFile)
	if err != nil {
		return err
	}
	targets, skipped, err := doctor.TargetsFromConfig(loaded.Config, *peerFilter, *trFilter)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("no dialable peer candidates found")
	}

	results := doctor.Probe(context.Background(), doctor.Config{
		Local:         id,
		LocalID:       core.NodeID(loaded.Config.Node.ID),
		DialTimeout:   *timeout,
		ProbeDuration: *probeDur,
	}, targets)

	warnings := make([]string, len(loaded.Warnings))
	for i, w := range loaded.Warnings {
		warnings[i] = w.String()
	}

	return writeDoctorOutputs(out, *asJSON, warnings, skipped, results, sysctls)
}

func writeDoctorOutputs(out io.Writer, asJSON bool, warnings, skipped []string, results []doctor.Result, sysctls []doctor.SysctlChange) error {
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Warnings []string              `json:"warnings,omitempty"`
			Skipped  []string              `json:"skipped_transports,omitempty"`
			Sysctl   []doctor.SysctlChange `json:"sysctl,omitempty"`
			Results  []doctor.Result       `json:"results,omitempty"`
		}{Warnings: warnings, Skipped: skipped, Sysctl: sysctls, Results: results})
	}
	return writeDoctorReport(out, warnings, skipped, results, sysctls)
}

func writeDoctorReport(out io.Writer, warnings, skipped []string, results []doctor.Result, sysctls []doctor.SysctlChange) error {
	for _, w := range warnings {
		fmt.Fprintln(out, "warning:", w)
	}
	if len(skipped) > 0 {
		fmt.Fprintf(out, "skipped uncompiled transports: %v\n", skipped)
	}
	if len(sysctls) > 0 {
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "SYSCTL\tBEFORE\tAFTER\tSTATUS")
		for i := range sysctls {
			s := &sysctls[i]
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Key, s.Before, s.After, s.Status)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		fmt.Fprintln(out)
	}
	if len(results) == 0 {
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "PEER\tTRANSPORT\tREMOTE\tSTATUS\tDIAL\tNOISE\tRTT\tJITTER\tLOSS\tVER\tSCORE")
	for i := range results {
		r := &results[i]
		if r.OK {
			fmt.Fprintf(tw, "%s\t%s\t%s\tok\t%.1fms\t%.1fms\t%.1fms\t%.1fms\t%.1f%%\tv%d\t%.1f\n",
				r.Peer, r.Transport, r.Remote, r.DialMS, r.NoiseMS, r.RTTMS, r.JitterMS, r.Loss*100, r.SessionVersion, r.Score)
		} else {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t-\t-\t-\t-\t-\t-\t-\n",
				r.Peer, r.Transport, r.Remote, r.Status)
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for i := range results {
		r := &results[i]
		if !r.OK && r.Hint != "" {
			fmt.Fprintf(out, "hint [%s %s %s]: %s\n", r.Peer, r.Transport, r.Remote, r.Hint)
		}
	}
	return nil
}
