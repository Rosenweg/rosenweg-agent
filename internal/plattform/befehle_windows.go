// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package plattform

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Rosenweg/rosenweg-agent/internal/ipc"
	"github.com/Rosenweg/rosenweg-agent/internal/protokoll"
)

// Befehle auf Windows. Jeder warnt zuerst, wer davorsitzt; Neustart und
// Netzstart überlassen die Wartezeit Windows selbst (shutdown /t), damit sie
// auch dann ablaufen, wenn der Agent inzwischen neu startet.
func (w *Windows) Ausfuehren(ctx context.Context, art string, roh json.RawMessage) (string, string) {
	switch art {
	case "nachricht":
		var p nachrichtParameter
		if err := lesen(roh, &p); err != nil || strings.TrimSpace(p.Text) == "" {
			return "abgelehnt", "kein Text"
		}
		n, err := anAlleSitzungen(p.Text, 0)
		if err != nil {
			return "fehler", err.Error()
		}
		if n == 0 {
			return "abgelehnt", "niemand angemeldet"
		}
		return "ok", fmt.Sprintf("angezeigt in %d Sitzung(en)", n)

	case "abmelden":
		var p verzoegerungParameter
		if err := lesen(roh, &p); err != nil {
			return "abgelehnt", err.Error()
		}
		vor := grenzen(p.VorwarnungSekunden, 30, 900, 60)
		s, err := sitzungen()
		if err != nil {
			return "fehler", err.Error()
		}
		if len(s) == 0 {
			return "abgelehnt", "niemand angemeldet"
		}
		text := "Sie werden in " + dauerText(vor) + " abgemeldet. Bitte jetzt speichern."
		if p.Text != "" {
			text = p.Text + "\n\n" + text
		}
		// Zuerst das Tray-Fenster mit Countdown; wo es eines gibt, entfällt
		// das einfache Windows-Meldungsfenster (sonst zwei Warnungen
		// übereinander). Sitzungen ohne Tray bekommen es wie bisher.
		mitTray := w.ankuendigen("abmelden", "Sie werden abgemeldet", p.Text, vor)
		for _, x := range s {
			if !mitTray[x.ID] {
				_ = nachrichtAnSitzung(x.ID, Absender, text, uint32(vor))
			}
		}
		go func(liste []sitzung) {
			time.Sleep(time.Duration(vor) * time.Second)
			for _, x := range liste {
				if err := sitzungAbmelden(x.ID); err != nil {
					w.Log.Warnung("Sitzung %d (%s) nicht abgemeldet: %v", x.ID, x.Name, err)
				} else {
					w.Log.Info("Sitzung %d (%s) abgemeldet", x.ID, x.Name)
				}
			}
		}(s)
		return "ok", fmt.Sprintf("%d Sitzung(en) werden in %s abgemeldet", len(s), dauerText(vor))

	case "neustart":
		var p verzoegerungParameter
		if err := lesen(roh, &p); err != nil {
			return "abgelehnt", err.Error()
		}
		verz := grenzen(p.VerzoegerungSekunden, 60, 3600, 300)
		if err := neustartPlanen(verz, p.Text, "Neustart durch die Technik Rosenweg"); err != nil {
			return "fehler", err.Error()
		}
		// "ok" heisst hier: geplant. Ob er stattfand, prüft Nachpruefen beim
		// nächsten Lebenszeichen und meldet "neustart-nicht-ausgefuehrt".
		w.neustartMerken("neustart", verz)
		w.ankuendigen("neustart", "Dieser Rechner startet neu", p.Text, verz)
		return "ok", "Neustart in " + dauerText(verz) + " geplant"

	case "netzstart_einmal":
		var p verzoegerungParameter
		if err := lesen(roh, &p); err != nil {
			return "abgelehnt", err.Error()
		}
		verz := grenzen(p.VerzoegerungSekunden, 60, 3600, 120)
		aus, err := w.netzstartSetzen(ctx)
		if err != nil {
			return "fehler", err.Error()
		}
		if err := neustartPlanen(verz, p.Text, "Neustart ins Sicherungs-System (einmal vom Netz)"); err != nil {
			// Der einmalige Netzstart ist gesetzt und verfällt erst mit dem
			// nächsten Start — ohne Neustart greift er beim nächsten von Hand.
			return "fehler", "Netzstart gesetzt, aber Neustart nicht geplant: " + err.Error()
		}
		w.neustartMerken("netzstart_einmal", verz)
		w.ankuendigen("netzstart_einmal", "Neustart für die Sicherung", p.Text, verz)
		return "ok", "Neustart vom Netz in " + dauerText(verz) + " geplant. " + aus

	case "aktualisieren":
		return w.aktualisieren(ctx)

	case "sicherung_vorbereiten":
		// Treiber, Gast-Agent, Secure Boot, BitLocker — der feste Schritt vor
		// "einmal vom Netz starten". Läuft, bis es fertig ist (der erste Lauf
		// lädt rund 840 MB); der Befehl gilt 15 Minuten, das Skript darf 12.
		return w.sicherungVorbereiten(ctx)
	}
	return "abgelehnt", "unbekannter Befehl " + art
}

func anAlleSitzungen(text string, sekunden uint32) (int, error) {
	s, err := sitzungen()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range s {
		if x.Zustand != windows.WTSActive {
			continue
		}
		if nachrichtAnSitzung(x.ID, Absender, text, sekunden) == nil {
			n++
		}
	}
	return n, nil
}

// neustartPlanen: shutdown.exe zeigt selbst die Warnung mit Countdown und
// lässt sich mit "shutdown /a" abbrechen — vor Ort und von der Technik.
// /d p:4:1 = geplant, Anwendung: Wartung.
func neustartPlanen(sekunden int, text, vorgabe string) error {
	if text == "" {
		text = vorgabe
	}
	text = Absender + ": " + text + " Bitte speichern."
	if len(text) > 500 {
		text = text[:500]
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(sys+`\shutdown.exe`, "/r", "/t", strconv.Itoa(sekunden), "/c", text, "/d", "p:4:1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if aus, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("shutdown: %v %s", err, strings.TrimSpace(string(aus)))
	}
	return nil
}

// netzstartSetzen ruft netzstart-einmal.ps1 aus os-stationen auf — dasselbe
// Skript, das man von Hand per RDP startet (sicherung/windows/). Es prüft
// Secure Boot, sucht den PXE-Eintrag und setzt ihn mit -Setzen als
// einmaliges nächstes Startziel; neu gestartet wird hier, mit Vorwarnung,
// nicht im Skript (-Neustart startet sofort).
func (w *Windows) netzstartSetzen(ctx context.Context) (string, error) {
	if _, err := os.Stat(w.K.NetzstartSkript); err != nil {
		return "", fmt.Errorf("netzstart-einmal.ps1 fehlt (%s) — kommt mit der Gruppenrichtlinie", w.K.NetzstartSkript)
	}
	ctx, abbruch := context.WithTimeout(ctx, 2*time.Minute)
	defer abbruch()
	cmd := exec.CommandContext(ctx, powershellPfad(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", w.K.NetzstartSkript, "-Setzen")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	aus, err := cmd.CombinedOutput()
	letzte := kurz(string(aus), 400)
	if err != nil {
		return "", fmt.Errorf("netzstart-einmal.ps1: %v — %s", err, letzte)
	}
	for _, z := range strings.Split(string(aus), "\n") {
		if strings.HasPrefix(strings.TrimSpace(z), "Gewaehlt:") {
			return strings.TrimSpace(z), nil
		}
	}
	return letzte, nil
}

// sicherungVorbereiten ruft netzstart-einmal.ps1 -Vorbereiten auf: installiert
// alle virtio-Treiber und den QEMU-Gast-Agenten, prüft Secure Boot und
// BitLocker und meldet das Ergebnis als eine JSON-Zeile. Es setzt keinen
// Netzstart und startet nicht neu.
func (w *Windows) sicherungVorbereiten(ctx context.Context) (string, string) {
	if _, err := os.Stat(w.K.NetzstartSkript); err != nil {
		return "fehler", fmt.Sprintf("netzstart-einmal.ps1 fehlt (%s) — kommt mit der Gruppenrichtlinie", w.K.NetzstartSkript)
	}
	ctx, abbruch := context.WithTimeout(ctx, 12*time.Minute)
	defer abbruch()
	cmd := exec.CommandContext(ctx, powershellPfad(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", w.K.NetzstartSkript, "-Vorbereiten")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	aus, err := cmd.CombinedOutput()
	return vorbereitungAuswerten(string(aus), err)
}

// aufgabeAktualisieren heisst die geplante Aufgabe, die agent-installieren.ps1
// der Gruppenrichtlinie anlegt (Variable $AufgabeName dort).
const aufgabeAktualisieren = "Rosenweg-Agent aktualisieren"

// aktualisieren startet diese Aufgabe sofort, damit eine neue Fassung ohne
// Neustart des PCs kommt. Die Aufgabe hält den Dienst an, tauscht die exe und
// startet ihn wieder — das Quittieren muss also vorher ankommen: gestartet
// wird erst nach einer kurzen Pause (die Quittung geht zwei Sekunden nach dem
// Befehl hinaus).
func (w *Windows) aktualisieren(ctx context.Context) (string, string) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return "fehler", err.Error()
	}
	schtasks := sys + `\schtasks.exe`
	q := exec.CommandContext(ctx, schtasks, "/Query", "/TN", aufgabeAktualisieren)
	q.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if aus, err := q.CombinedOutput(); err != nil {
		return "fehler", fmt.Sprintf("Aufgabe %q fehlt — kommt mit der Gruppenrichtlinie: %v %s", aufgabeAktualisieren, err, kurz(string(aus), 200))
	}
	go func() {
		time.Sleep(10 * time.Second)
		cmd := exec.Command(schtasks, "/Run", "/TN", aufgabeAktualisieren)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if aus, err := cmd.CombinedOutput(); err != nil {
			w.Log.Warnung("Aufgabe %q nicht gestartet: %v %s", aufgabeAktualisieren, err, kurz(string(aus), 200))
		} else {
			w.Log.Info("Aufgabe %q gestartet", aufgabeAktualisieren)
		}
	}()
	return "ok", "Aktualisierung startet in 10 s; der Dienst hält dabei kurz an. Neue Fassung siehe nächstes Lebenszeichen."
}

// ankuendigen zeigt den Tray-Programmen die Vorwarnung mit Countdown. Zurück:
// die Sitzungen, in denen ein Tray sie angenommen hat.
func (w *Windows) ankuendigen(art, titel, text string, sekunden int) map[uint32]bool {
	aus := map[uint32]bool{}
	if w.Hub == nil {
		return aus
	}
	sitz, err := w.Hub.Ankuendigen(ipc.Ankuendigung{Art: art, Titel: titel, Text: text,
		Ende: time.Now().Add(time.Duration(sekunden) * time.Second)})
	if err != nil {
		w.Log.Warnung("Ankündigung %s: %v", art, err)
	}
	for _, s := range sitz {
		aus[s] = true
	}
	return aus
}

// neustartZustand merkt, dass ein Neustart geplant ist (neustart.json im
// Datenverzeichnis, nur SYSTEM und Administratoren).
type neustartZustand struct {
	Art     string    `json:"art"`
	Geplant time.Time `json:"geplant"` // Zeitpunkt, zu dem er stattfinden sollte
}

func (w *Windows) neustartMerken(art string, sekunden int) {
	z := neustartZustand{Art: art, Geplant: time.Now().Add(time.Duration(sekunden) * time.Second)}
	if err := zustandSpeichern(filepath.Join(w.K.Daten, "neustart.json"), z); err != nil {
		w.Log.Warnung("neustart.json nicht geschrieben: %v", err)
	}
}

// Nachpruefen meldet einen Neustart, der geplant war und nicht stattfand
// (abgebrochen mit "shutdown /a", von einer Richtlinie oder einem Programm).
// "ok" im Quittungstext hiess nur "geplant"; erst das Ergebnis hier sagt, ob er
// geschah. Zur Verwaltung geht die Meldung "neustart-nicht-ausgefuehrt".
func (w *Windows) Nachpruefen() []protokoll.Meldung {
	pfad := filepath.Join(w.K.Daten, "neustart.json")
	var z neustartZustand
	if !zustandLesen(pfad, &z) {
		return nil
	}
	switch neustartPruefen(z.Geplant, time.Now(), time.Duration(laufzeitSekunden())*time.Second) {
	case "ausgefuehrt":
		_ = os.Remove(pfad)
		w.Log.Info("Neustart (%s) wie geplant ausgeführt", z.Art)
	case "nicht-ausgefuehrt":
		_ = os.Remove(pfad)
		w.Log.Warnung("Neustart (%s) für %s fand nicht statt", z.Art, z.Geplant.Format("15:04:05"))
		return []protokoll.Meldung{{Art: "neustart-nicht-ausgefuehrt",
			Text: fmt.Sprintf("%s für %s geplant, der Rechner läuft seit %s weiter (abgebrochen?)",
				z.Art, z.Geplant.Local().Format("02.01. 15:04"), dauerText(int(laufzeitSekunden())))}}
	}
	return nil
}
