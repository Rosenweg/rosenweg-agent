// SPDX-License-Identifier: GPL-3.0-or-later

// Package tray ist das Programm im Infobereich (Windows): Symbol grün/gelb/rot,
// Ankündigungen mit Countdown, „Problem melden". Es läuft als normale
// Benutzerin bzw. normaler Benutzer und spricht mit dem Dienst nur über die
// Pipe von internal/ipc — dort steht, warum das so eng ist.
//
// Die Fenster sind kleine PowerShell-Skripte mit Windows Forms (in Windows
// 10/11 dabei, wie schon beim Inventar des Dienstes): so braucht das Programm
// weder cgo noch ein Oberflächen-Paket. Ein Skript bekommt seine Daten als
// Base64 in einer Umgebungsvariable (kein Zusammenbauen von Befehlszeilen aus
// fremdem Text) und läuft über -EncodedCommand (unabhängig von der
// Ausführungsrichtlinie für Dateien).
package tray

import (
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"unicode/utf16"
)

//go:embed skripte/ankuendigung.ps1
var skriptAnkuendigung string

//go:embed skripte/hilfe.ps1
var skriptHilfe string

//go:embed skripte/hinweis.ps1
var skriptHinweis string

// maxBefehlszeile: CreateProcess erlaubt 32767 Zeichen.
const maxBefehlszeile = 30000

// Argumente für powershell.exe, die das Skript ausführen.
func Argumente(skript string) ([]string, error) {
	u := utf16.Encode([]rune(skript))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	kodiert := base64.StdEncoding.EncodeToString(b)
	if len(kodiert) > maxBefehlszeile {
		return nil, errors.New("Skript zu lang für die Befehlszeile")
	}
	return []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", kodiert}, nil
}

// Daten kodiert die Eingabe eines Skripts (Wert für ROSENWEG_DATEN).
func Daten(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}
