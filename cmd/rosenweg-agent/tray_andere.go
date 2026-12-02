// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package main

import (
	"context"

	"github.com/Rosenweg/rosenweg-agent/internal/agent"
	"github.com/Rosenweg/rosenweg-agent/internal/konfig"
	"github.com/Rosenweg/rosenweg-agent/internal/logbuch"
)

// Das Tray-Programm gibt es nur für Windows.
func trayAnbinden(*agent.Agent, any, konfig.Konfig, string, *logbuch.Logbuch) func(context.Context) {
	return func(context.Context) {}
}
