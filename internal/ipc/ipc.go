// SPDX-License-Identifier: GPL-3.0-or-later

// Package ipc ist die Verbindung zwischen dem Windows-Dienst (SYSTEM) und dem
// Tray-Programm (normale Benutzerin, normaler Benutzer): eine Named Pipe, auf
// der Textzeilen mit JSON laufen.
//
// Warum so eng gefasst — das ist die Sicherheitsgrenze des Ganzen:
//
// Der Dienst läuft mit Systemrechten, das Tray-Programm ohne. Jeder, der
// angemeldet ist, kann sich mit der Pipe verbinden (die ACL lässt nur
// interaktive Anmeldungen, nicht das Netz, zu), und jede Eingabe dort ist
// Eingabe eines Benutzers. Deshalb gilt für diese Pipe, und nur dafür ist sie
// da:
//
//	Dienst -> Tray:  Status zeigen und Ankündigungen (Vorwarnung vor
//	                 Neustart, Abmeldung, Sicherung) anzeigen lassen.
//	Tray -> Dienst:  eine Hilfemeldung abgeben (Text, optional ein vom
//	                 Benutzer bestätigtes Bildschirmfoto).
//
// Es gibt keinen Befehl, keinen Pfad, keinen Programmaufruf und keinen
// Parameter, der etwas auf dem Rechner auslöst. Alles, was von der Pipe kommt,
// wird nur geprüft (Länge, Zeichen, Bildformat) und weitergereicht — an die
// Verwaltung, nie an die Windows-Shell. Befehle für den Rechner (Neustart,
// Sperre, Abmelden) kommen weiter nur von der Verwaltung über das
// Lebenszeichen, Gruppe technik. Wer die Pipe öffnet, kann dem Rechner also
// nichts befehlen; im schlimmsten Fall schickt er der Technik eine
// unerwünschte Hilfemeldung, und das ist auf wenige je Stunde begrenzt.
//
// Umgekehrt prüft das Tray-Programm, dass am anderen Ende wirklich der Dienst
// RosenwegAgent sitzt (Prozess-Kennung der Pipe gegen die des Dienstes), damit
// niemand eine gleichnamige Pipe vorab besetzt und der Benutzerin gefälschte
// Ankündigungen oder ein Bildschirmfoto abnimmt.
package ipc

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image/jpeg"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// PipeName ist der Name der Pipe auf Windows.
const PipeName = `\\.\pipe\RosenwegAgent-Tray`

// ProtokollVersion der Pipe (nicht die des Stationen-Protokolls).
const ProtokollVersion = 1

// Grenzen. Alles, was länger ist, wird abgelehnt, nicht gekürzt — ausser
// Texte, die der Dienst selbst an den Tray schickt.
const (
	MaxHalloZeile   = 4 << 10 // erste Zeile eines Clients
	MaxZeile        = 4 << 20 // eine Zeile mit Hilfemeldung samt Bild (Base64)
	MaxBild         = 2 << 20 // Bildschirmfoto als JPEG, Bytes
	MaxBildKante    = 4096    // Pixel je Seite
	MaxHilfeText    = 1000    // Zeichen
	MinHilfeText    = 5       // Zeichen (nach dem Kürzen)
	MaxAnkText      = 500     // Zeichen
	MaxSekunden     = 3600    // Ankündigung: Zeit bis zur Aktion
	AbstandHilfe    = time.Minute
	MaxHilfeProStd  = 6 // je Rechner, alle Benutzer zusammen
	MaxVerbindungen = 16
)

// Zustände des Symbols.
const (
	Verbunden = "verbunden" // grün
	Probleme  = "probleme"  // gelb
	Getrennt  = "getrennt"  // rot
)

// Status: die Rohdaten, aus denen der Tray Farbe und Text macht. Der Dienst
// schickt Tatsachen, keine Bewertung — so bleibt die Farbe auch richtig, wenn
// der Dienst hängt und nichts mehr schickt (der Tray rechnet mit seiner Uhr).
type Status struct {
	Version       string    `json:"version"`
	Rechner       string    `json:"rechner"`
	LetzteMeldung time.Time `json:"letzte_meldung"`        // letztes erfolgreiches Lebenszeichen; null = noch keines
	LetzterOK     bool      `json:"letzter_ok"`            // war der letzte Versuch erfolgreich?
	Fehler        string    `json:"fehler,omitempty"`      // kurz, wenn nicht
	Abgewiesen    bool      `json:"abgewiesen,omitempty"`  // der Server führt diesen Rechner nicht
	Warnung       string    `json:"warnung,omitempty"`     // z. B. Inventar unvollständig
	Gesperrt      bool      `json:"gesperrt,omitempty"`    // von der Technik gesperrt
	SperrGrund    string    `json:"sperr_grund,omitempty"` //
	Intervall     int       `json:"intervall_sekunden"`    // wie oft der Dienst meldet
	Jetzt         time.Time `json:"jetzt"`                 // Uhr des Dienstes beim Senden
}

// Ankuendigung: Vorwarnung vor etwas, das auf diesem Rechner geschieht.
type Ankuendigung struct {
	ID    int64     `json:"id"`
	Art   string    `json:"art"` // neustart | abmelden | netzstart_einmal
	Titel string    `json:"titel"`
	Text  string    `json:"text"` // Text aus dem Befehl der Technik (kann leer sein)
	Ende  time.Time `json:"ende"` // Zeitpunkt der Aktion
}

// Arten, die der Tray anzeigt. Alles andere verwirft er.
var Arten = map[string]bool{"neustart": true, "abmelden": true, "netzstart_einmal": true}

// Nachricht ist eine Zeile auf der Pipe. T bestimmt, welche Felder gelten.
//
//	Dienst -> Tray: hallo, status, ankuendigung, hilfe_antwort
//	Tray -> Dienst: hallo, hilfe
type Nachricht struct {
	T string `json:"t"`
	V int    `json:"v,omitempty"`

	// hallo (Dienst): was dieser Tray anbieten darf
	Hilfe    bool   `json:"hilfe,omitempty"`    // Menüpunkt „Problem melden" anbieten
	Bild     bool   `json:"bild,omitempty"`     // Bildschirmfoto möglich (nur mit Endpunkt)
	Benutzer string `json:"benutzer,omitempty"` // wie der Dienst die Sitzung sieht

	Status       *Status       `json:"status,omitempty"`
	Ankuendigung *Ankuendigung `json:"ankuendigung,omitempty"`

	// hilfe (Tray): Text und optional ein JPEG, Base64
	Text           string `json:"text,omitempty"`
	BildJPEG       []byte `json:"bild_jpeg,omitempty"` // encoding/json: Base64
	BildBestaetigt bool   `json:"bild_bestaetigt,omitempty"`

	// hilfe_antwort (Dienst)
	OK bool `json:"ok,omitempty"`
}

// ZeileLesen liest eine Zeile bis höchstens max Bytes (ohne Zeilenende). Eine
// längere Zeile ist ein Fehler — der Rest wird nicht gelesen.
func ZeileLesen(r *bufio.Reader, max int) ([]byte, error) {
	var puffer []byte
	for {
		teil, err := r.ReadSlice('\n')
		puffer = append(puffer, teil...)
		if len(puffer) > max+2 { // +2: \r\n
			return nil, fmt.Errorf("Zeile länger als %d Bytes", max)
		}
		switch {
		case err == nil:
			z := puffer[:len(puffer)-1]
			if n := len(z); n > 0 && z[n-1] == '\r' {
				z = z[:n-1]
			}
			if len(z) > max {
				return nil, fmt.Errorf("Zeile länger als %d Bytes", max)
			}
			return z, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

// Bereinigen macht aus beliebigem Text eine Anzeige: gültiges UTF-8, keine
// Steuerzeichen (Zeilenumbruch bleibt), höchstens max Zeichen, getrimmt.
func Bereinigen(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\r' {
			continue
		}
		if r == '\t' {
			r = ' '
		}
		if r != '\n' && (unicode.IsControl(r) || !unicode.IsPrint(r) && !unicode.IsSpace(r)) {
			continue
		}
		if n >= max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// HilfePruefen prüft, was ein Tray als Hilfemeldung schickt. Fehler sind für
// die Person bestimmt (deutsch, knapp). Ein Bild gilt nur, wenn bestaetigt
// ist; ohne Bestätigung wird es verworfen, nicht mitgeschickt.
func HilfePruefen(text string, bild []byte, bestaetigt bool, bildErlaubt bool) (string, []byte, error) {
	if utf8.RuneCountInString(text) > MaxHilfeText {
		return "", nil, fmt.Errorf("Der Text ist zu lang (höchstens %d Zeichen).", MaxHilfeText)
	}
	text = Bereinigen(text, MaxHilfeText)
	if utf8.RuneCountInString(text) < MinHilfeText {
		return "", nil, errors.New("Bitte beschreiben Sie das Problem kurz in einem Satz.")
	}
	if len(bild) == 0 || !bestaetigt || !bildErlaubt {
		return text, nil, nil
	}
	if len(bild) > MaxBild {
		return "", nil, errors.New("Das Bildschirmfoto ist zu gross.")
	}
	if len(bild) < 4 || bild[0] != 0xFF || bild[1] != 0xD8 || bild[2] != 0xFF {
		return "", nil, errors.New("Das Bildschirmfoto ist kein JPEG-Bild.")
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(bild))
	if err != nil || c.Width < 1 || c.Height < 1 || c.Width > MaxBildKante || c.Height > MaxBildKante {
		return "", nil, errors.New("Das Bildschirmfoto ist ungültig.")
	}
	return text, bild, nil
}

// AnkuendigungPruefen bereinigt eine Ankündigung, bevor der Dienst sie
// verschickt (Text stammt aus dem Befehl der Technik).
func AnkuendigungPruefen(a Ankuendigung) (Ankuendigung, error) {
	if !Arten[a.Art] {
		return a, fmt.Errorf("unbekannte Art %q", a.Art)
	}
	a.Titel = Bereinigen(a.Titel, 80)
	a.Text = Bereinigen(a.Text, MaxAnkText)
	return a, nil
}

// Bewerten macht aus den Rohdaten Farbe und Zeile (der Tray ruft das mit
// seiner Uhr; jetzt ist die Uhr des Trays).
func Bewerten(s Status, jetzt time.Time) (zustand, zeile string) {
	if s.Abgewiesen {
		return Getrennt, "Der Server führt diesen Rechner nicht (mehr)."
	}
	alter := time.Duration(-1)
	if !s.LetzteMeldung.IsZero() {
		alter = jetzt.Sub(s.LetzteMeldung)
	}
	frist := time.Duration(s.Intervall) * time.Second * 3
	if frist < 6*time.Minute {
		frist = 6 * time.Minute
	}
	switch {
	case alter < 0:
		if s.Fehler != "" {
			return Getrennt, "Noch keine Meldung an den Server: " + s.Fehler
		}
		return Getrennt, "Noch keine Meldung an den Server."
	case alter > 15*time.Minute:
		return Getrennt, "Seit über 15 Minuten keine Verbindung zum Server."
	case alter > frist || !s.LetzterOK:
		t := "Der Server antwortet nicht."
		if s.Fehler != "" {
			t = s.Fehler
		}
		return Probleme, t
	case s.Gesperrt:
		t := "Dieser Rechner ist von der Technik gesperrt."
		if s.SperrGrund != "" {
			t += " Grund: " + s.SperrGrund
		}
		return Probleme, t
	case s.Warnung != "":
		return Probleme, s.Warnung
	}
	return Verbunden, "Alles in Ordnung."
}

// Vor sagt „vor 3 min" o. ä.
func Vor(t, jetzt time.Time) string {
	if t.IsZero() {
		return "noch nie"
	}
	d := jetzt.Sub(t)
	switch {
	case d < 0, d < 90*time.Second:
		return "gerade eben"
	case d < 90*time.Minute:
		return fmt.Sprintf("vor %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("vor %d h", int(d.Hours()))
	}
	return fmt.Sprintf("vor %d Tagen", int(d.Hours()/24))
}
