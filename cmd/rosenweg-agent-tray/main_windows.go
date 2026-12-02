// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

// rosenweg-agent-tray — Symbol im Infobereich zum Rosenweg-Agenten: Status
// (grün/gelb/rot), Vorwarnungen mit Countdown und „Problem melden". Startet
// bei jeder Anmeldung (Run-Schlüssel, eingetragen von „rosenweg-agent
// installieren"), läuft ohne Administratorrechte und spricht nur über die
// Pipe mit dem Dienst (internal/ipc). Gebaut als Windows-GUI-Programm
// (-ldflags -H=windowsgui), damit kein Konsolenfenster aufgeht.
package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/Rosenweg/rosenweg-agent/internal/logbuch"
	"github.com/Rosenweg/rosenweg-agent/internal/tray"
)

// version setzt der Bau (-ldflags "-X main.version=…", siehe Makefile).
var version = "0.0.0-dev"

func main() {
	// Ein Symbol je Anmeldesitzung.
	name, _ := windows.UTF16PtrFromString(`Local\RosenwegAgentTray`)
	m, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		return // schon eines da (ERROR_ALREADY_EXISTS) oder nicht möglich
	}
	defer windows.CloseHandle(m)

	pfad := ""
	if d, err := os.UserCacheDir(); err == nil {
		pfad = filepath.Join(d, "Rosenweg", "Tray", "tray.log")
	}
	log := logbuch.Neu(pfad, nil)
	defer log.Schliessen()
	log.Info("Tray startet (Version %s)", version)
	(&tray.App{Version: version, Log: log}).Laufen()
	log.Info("Tray beendet")
}
