// SPDX-License-Identifier: AGPL-3.0-only
//
// OpenStor Migrator
// Copyright (C) 2026 OpenStor contributors

package cmd

import (
	"fmt"
	"io"
	"os"
)

// Version is overridden at build time through -ldflags.
var Version = "devel"

// Main runs the migrator CLI and returns the process exit code.
func Main(args []string) int {
	return Run(args, os.Stdout, os.Stderr)
}

// Run executes the CLI with explicit output streams.
func Run(args []string, out, errOut io.Writer) int {
	if len(args) > 1 {
		switch args[1] {
		case "--version", "-v", "version":
			fmt.Fprintf(out, "migrator %s\n", Version)
			return 0
		case "--help", "-h", "help":
			printUsage(out)
			return 0
		default:
			fmt.Fprintf(errOut, "migrator: unknown command %q\n", args[1])
			printUsage(errOut)
			return 2
		}
	}
	printUsage(out)
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "OpenStor Migrator converts supported MinIO deployments to OpenStor OSXL 1.0.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  migrator --version")
	fmt.Fprintln(w, "  migrator --help")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Migration commands are not implemented yet.")
}
