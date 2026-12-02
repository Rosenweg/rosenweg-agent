// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package main

import (
	"context"
	"strings"
	"time"

	"github.com/Rosenweg/rosenweg-agent/internal/agent"
	"github.com/Rosenweg/rosenweg-agent/internal/ipc"
	"github.com/Rosenweg/rosenweg-agent/internal/konfig"
	"github.com/Rosenweg/rosenweg-agent/internal/logbuch"
	"github.com/Rosenweg/rosenweg-agent/internal/plattform"
)

// trayAnbinden verbindet Agent und Tray-Programm über die Pipe (internal/ipc):
// Status aus dem Agenten, Ankündigungen aus den Befehlen, Hilfemeldungen
// zurück. Zurück: was beim Start des Dienstes aufzurufen ist.
func trayAnbinden(a *agent.Agent, p any, k konfig.Konfig, version string, log *logbuch.Logbuch) func(ctx context.Context) {
	hub := &ipc.Hub{}
	a.Hilfe = k.Hilfe
	hub.Hilfe, hub.BildErlaubt = a.HilfeSenke(), a.BildMoeglich()
	if w, ok := p.(*plattform.Windows); ok {
		w.Hub = hub
	}
	var letzte time.Time
	rechner := strings.ToUpper(hostnameOderLeer())
	a.Beobachter = func(b agent.Beobachtung) {
		if b.OK {
			letzte = b.Zeit
		}
		hub.SetzeStatus(ipc.Status{
			Version: version, Rechner: rechner, LetzteMeldung: letzte, LetzterOK: b.OK,
			Fehler: b.Fehler, Abgewiesen: b.Abgewiesen, Warnung: b.Warnung,
			Gesperrt: b.Gesperrt, SperrGrund: b.SperrGrund, Intervall: int(b.Intervall / time.Second),
		})
	}
	hub.SetzeStatus(ipc.Status{Version: version, Rechner: rechner, Fehler: "Der Agent startet.", Intervall: 120})
	return func(ctx context.Context) {
		s := &ipc.Server{
			Hub:          hub,
			Sitzungsname: plattform.SitzungsName,
			Info:         log.Info,
			Warnung:      log.Warnung,
		}
		go func() {
			if err := s.Dienen(ctx); err != nil {
				log.Fehler("Pipe für das Tray-Programm: %v (Symbol im Infobereich zeigt dann „getrennt“)", err)
			}
		}()
	}
}
