package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"marmot/tools/ledgercheck"
)

func main() {
	repoRoot := flag.String("repo", "..", "path to repository root")
	ledgerPath := flag.String("ledger", "../docs/marmot-remediation-ledger.json", "path to remediation ledger JSON")
	renderOut := flag.String("render", "", "optional path to write rendered Markdown report")
	printHash := flag.Bool("print-manifest", false, "print current effective input manifest hash and exit")
	flag.Parse()

	absRepo, err := filepath.Abs(*repoRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve repo: %v\n", err)
		os.Exit(2)
	}
	manifest, err := ledgercheck.ComputeInputManifestHash(absRepo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compute manifest: %v\n", err)
		os.Exit(2)
	}
	if *printHash {
		fmt.Println(manifest)
		return
	}

	l, err := ledgercheck.Load(*ledgerPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load ledger: %v\n", err)
		os.Exit(2)
	}
	if *renderOut != "" {
		md := ledgercheck.RenderMarkdown(l)
		if err := os.WriteFile(*renderOut, []byte(md), 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "write markdown: %v\n", err)
			os.Exit(2)
		}
	}
	errs := ledgercheck.Validate(l, absRepo, manifest)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "LEDGER VIOLATION: %v\n", e)
		}
		os.Exit(1)
	}
	fmt.Printf("LEDGER OK (stages=%d rows=%d manifest=%s)\n", len(l.Stages), len(l.Rows), manifest[:12])
}
