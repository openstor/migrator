// SPDX-License-Identifier: AGPL-3.0-only
//
// OpenStor Migrator
// Copyright (C) 2026 OpenStor contributors

package main

import (
	"os"

	"github.com/openstor/migrator/cmd"
)

func main() {
	os.Exit(cmd.Main(os.Args))
}
