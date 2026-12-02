// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// ErrKeinDienst: den Dienst gibt es auf diesem Rechner nicht (mehr).
var ErrKeinDienst = errors.New("Dienst nicht installiert")

// Verbindung ist die Seite des Trays.
type Verbindung struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex // Schreiben
	// Was der Dienst anbietet.
	Hilfe, Bild bool
	Benutzer    string
}

// Verbinden öffnet die Pipe und prüft, dass am anderen Ende der Dienst sitzt:
// die Prozess-Kennung des Pipe-Servers muss die des laufenden Dienstes sein.
// Sonst könnte ein Benutzer vorab eine Pipe gleichen Namens besetzen und dem
// Tray Ankündigungen unterschieben oder Hilfemeldungen samt Bildschirmfoto
// abfangen.
func Verbinden(ctx context.Context, dienstName string) (*Verbindung, error) {
	soll, err := dienstPID(dienstName)
	if err != nil {
		return nil, err
	}
	if soll == 0 {
		return nil, errors.New("Dienst läuft nicht")
	}
	t, abbruch := context.WithTimeout(ctx, 5*time.Second)
	defer abbruch()
	c, err := winio.DialPipeContext(t, PipeName)
	if err != nil {
		return nil, err
	}
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		c.Close()
		return nil, errors.New("Pipe ohne Kennung")
	}
	var ist uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(f.Fd()), &ist); err != nil || ist != soll {
		c.Close()
		return nil, fmt.Errorf("Pipe gehört nicht dem Dienst (Prozess %d statt %d)", ist, soll)
	}
	v := &Verbindung{c: c, r: bufio.NewReaderSize(c, 64<<10)}
	if err := v.schreiben(Nachricht{T: "hallo", V: ProtokollVersion}); err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	n, err := v.Lesen()
	_ = c.SetReadDeadline(time.Time{})
	if err != nil || n.T != "hallo" || n.V != ProtokollVersion {
		c.Close()
		return nil, errors.New("Dienst antwortet nicht wie erwartet")
	}
	v.Hilfe, v.Bild, v.Benutzer = n.Hilfe, n.Bild, n.Benutzer
	return v, nil
}

// Lesen liefert die nächste Nachricht vom Dienst. Unbekannte Arten und
// unbrauchbare Inhalte sind ein Fehler (Verbindung schliessen).
func (v *Verbindung) Lesen() (Nachricht, error) {
	z, err := ZeileLesen(v.r, 64<<10)
	if err != nil {
		return Nachricht{}, err
	}
	var n Nachricht
	if err := json.Unmarshal(z, &n); err != nil {
		return n, err
	}
	switch n.T {
	case "hallo", "hilfe_antwort":
		n.Text = Bereinigen(n.Text, 500)
	case "status":
		if n.Status == nil {
			return n, errors.New("status ohne Inhalt")
		}
		st := n.Status
		st.Fehler, st.Warnung, st.SperrGrund = Bereinigen(st.Fehler, 300), Bereinigen(st.Warnung, 300), Bereinigen(st.SperrGrund, 300)
		st.Version, st.Rechner = Bereinigen(st.Version, 40), Bereinigen(st.Rechner, 63)
	case "ankuendigung":
		if n.Ankuendigung == nil {
			return n, errors.New("ankuendigung ohne Inhalt")
		}
		a, err := AnkuendigungPruefen(*n.Ankuendigung)
		if err != nil {
			return n, err
		}
		n.Ankuendigung = &a
	default:
		return n, fmt.Errorf("unbekannte Nachricht %q", n.T)
	}
	return n, nil
}

func (v *Verbindung) schreiben(n Nachricht) error {
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	_ = v.c.SetWriteDeadline(time.Now().Add(20 * time.Second))
	_, err = v.c.Write(append(b, '\n'))
	return err
}

// HilfeSenden schickt die Meldung; die Antwort kommt über Lesen.
func (v *Verbindung) HilfeSenden(text string, bild []byte, bestaetigt bool) error {
	return v.schreiben(Nachricht{T: "hilfe", Text: text, BildJPEG: bild, BildBestaetigt: bestaetigt})
}

// Frist: ohne Nachricht bis dahin gilt die Verbindung als tot (der Dienst
// schickt alle 30 s den Stand).
func (v *Verbindung) Frist(d time.Duration) { _ = v.c.SetReadDeadline(time.Now().Add(d)) }

func (v *Verbindung) Schliessen() { _ = v.c.Close() }

// dienstPID: Prozess-Kennung des laufenden Dienstes (0 = gestoppt). Nur
// Leserechte am Dienst-Manager und am Dienst — die hat jeder Benutzer.
func dienstPID(name string) (uint32, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(m)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	s, err := windows.OpenService(m, n, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return 0, ErrKeinDienst
		}
		return 0, err
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS_PROCESS
	var gebraucht uint32
	if err := windows.QueryServiceStatusEx(s, windows.SC_STATUS_PROCESS_INFO,
		(*byte)(unsafe.Pointer(&st)), uint32(unsafe.Sizeof(st)), &gebraucht); err != nil {
		return 0, err
	}
	if st.CurrentState != windows.SERVICE_RUNNING {
		return 0, nil
	}
	return st.ProcessId, nil
}
