// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

// rosenweg-agent-tray gibt es nur für Windows.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "rosenweg-agent-tray läuft nur unter Windows.")
	os.Exit(2)
}
