// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// Zugriffsliste der Pipe (SDDL), geschützt (P = nichts erben):
//
//	(D;;GA;;;NU)        Anmeldungen über das Netz: nie (die Pipe ist nur lokal)
//	(A;;GA;;;SY)        SYSTEM (der Dienst selbst)
//	(A;;GA;;;BA)        Administratoren
//	(A;;0x100083;;;IU)  interaktiv Angemeldete: nur lesen und schreiben
//	                    (SYNCHRONIZE | FILE_READ_ATTRIBUTES | FILE_WRITE_DATA |
//	                    FILE_READ_DATA) — ausdrücklich ohne FILE_CREATE_PIPE_INSTANCE
//	                    (= FILE_APPEND_DATA, steckt in GENERIC_WRITE): ein
//	                    Benutzer kann keine zweite Pipe gleichen Namens aufmachen.
//
// Wer nicht in der Liste steht (Gast, Dienstkonten, Prozesse mit
// eingeschränktem Token), kommt nicht hinein.
const sddl = "D:P(D;;GA;;;NU)(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x100083;;;IU)"

// Optionen des Servers.
type Server struct {
	Hub *Hub
	// Sitzungsname liefert „DOMÄNE\name" zur Sitzungsnummer (aus WTS); kann
	// leer zurückgeben.
	Sitzungsname func(sitzung uint32) string
	Info         func(format string, a ...any)
	Warnung      func(format string, a ...any)
}

// Dienen öffnet die Pipe und bedient Verbindungen, bis ctx endet. Die Pipe
// wird mit FILE_FLAG_FIRST_PIPE_INSTANCE angelegt (go-winio beim ersten
// Aufruf): ist der Name schon besetzt, scheitert Dienen, statt eine
// fremde Pipe zu übernehmen.
func (s *Server) Dienen(ctx context.Context) error {
	l, err := winio.ListenPipe(PipeName, &winio.PipeConfig{
		SecurityDescriptor: sddl,
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); l.Close() }()
	var offen atomic.Int32
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			time.Sleep(time.Second)
			continue
		}
		if offen.Add(1) > MaxVerbindungen {
			offen.Add(-1)
			c.Close()
			continue
		}
		go func() {
			defer offen.Add(-1)
			defer c.Close()
			s.bedienen(ctx, c)
		}()
	}
}

func (s *Server) bedienen(ctx context.Context, c net.Conn) {
	// Wer ist das? Kennung des Prozesses, daraus die Sitzung, daraus die Person.
	var sitzung uint32
	benutzer := ""
	if f, ok := c.(interface{ Fd() uintptr }); ok {
		var pid uint32
		if windows.GetNamedPipeClientProcessId(windows.Handle(f.Fd()), &pid) == nil {
			if windows.ProcessIdToSessionId(pid, &sitzung) == nil && s.Sitzungsname != nil {
				benutzer = s.Sitzungsname(sitzung)
			}
		}
	}

	r := bufio.NewReaderSize(c, 8<<10)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	z, err := ZeileLesen(r, MaxHalloZeile)
	if err != nil {
		return
	}
	var h Nachricht
	if strikt(z, &h) != nil || h.T != "hallo" || h.V != ProtokollVersion {
		return
	}
	_ = c.SetReadDeadline(time.Time{})

	abo := s.Hub.Abonnieren(sitzung, benutzer)
	defer abo.Schliessen()
	aus := make(chan Nachricht, 4) // Antworten auf Hilfemeldungen
	ende := make(chan struct{})

	senden := func(n Nachricht) bool {
		b, err := json.Marshal(n)
		if err != nil {
			return false
		}
		_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err = c.Write(append(b, '\n'))
		return err == nil
	}
	if !senden(Nachricht{T: "hallo", V: ProtokollVersion, Hilfe: s.Hub.Hilfe != nil,
		Bild: s.Hub.Hilfe != nil && s.Hub.BildErlaubt, Benutzer: benutzer}) {
		return
	}

	// Lesen: nur "hilfe" ist erlaubt; alles andere beendet die Verbindung.
	go func() {
		defer close(ende)
		for {
			z, err := ZeileLesen(r, MaxZeile)
			if err != nil {
				return
			}
			var m Nachricht
			if strikt(z, &m) != nil || m.T != "hilfe" {
				return
			}
			// Eine Meldung nach der anderen je Verbindung (das Weiterreichen kann
			// dauern); der Hub begrenzt zusätzlich die Zahl je Minute und Stunde.
			ant := s.Hub.HilfeAnnehmen(ctx, abo, m.Text, m.BildJPEG, m.BildBestaetigt)
			select {
			case aus <- ant:
			default:
				return
			}
		}
	}()

	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case n := <-abo.C:
			if !senden(n) {
				return
			}
		case n := <-aus:
			if !senden(n) {
				return
			}
		case <-tick.C:
			// Lebenszeichen an den Tray: aktueller Stand (mit Uhrzeit) — daran
			// merkt er auch, wenn der Dienst nicht mehr antwortet.
			st := s.Hub.Stand()
			st.Jetzt = time.Now()
			if !senden(Nachricht{T: "status", Status: &st}) {
				return
			}
		case <-ende:
			return
		case <-ctx.Done():
			return
		}
	}
}

// strikt: unbekannte Felder sind ein Fehler.
func strikt(z []byte, ziel *Nachricht) error {
	d := json.NewDecoder(bytesReader(z))
	d.DisallowUnknownFields()
	return d.Decode(ziel)
}
