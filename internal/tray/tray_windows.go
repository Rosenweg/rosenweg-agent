// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package tray

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"

	symbole "github.com/Rosenweg/rosenweg-agent/assets/tray"
	"github.com/Rosenweg/rosenweg-agent/internal/dienst"
	"github.com/Rosenweg/rosenweg-agent/internal/ipc"
	"github.com/Rosenweg/rosenweg-agent/internal/logbuch"
)

// Log ist die Protokolldatei des Trays (%LocalAppData%\Rosenweg\Tray\tray.log).
type App struct {
	Version string
	Log     *logbuch.Logbuch

	ctx     context.Context
	abbruch context.CancelFunc

	mu       sync.Mutex
	status   *ipc.Status
	getrennt string // Grund, wenn keine Verbindung zum Dienst besteht
	conn     *ipc.Verbindung
	hilfe    bool
	bild     bool
	zuletzt  map[string]int64   // Art -> ID der Ankündigung, die schon angezeigt wird
	fenster  map[string]func()  // Art -> Fenster schliessen
	antwort  chan ipc.Nachricht // Antworten auf Hilfemeldungen
	offen    bool               // Hilfe-Fenster offen

	mVersion, mRechner, mStatus, mDetail, mLetzte, mHilfe *systray.MenuItem
}

// Laufen blockiert, bis das Programm beendet wird.
func (a *App) Laufen() {
	a.ctx, a.abbruch = context.WithCancel(context.Background())
	a.zuletzt, a.fenster = map[string]int64{}, map[string]func(){}
	a.antwort = make(chan ipc.Nachricht, 2)
	a.getrennt = "Verbindung zum Dienst wird hergestellt …"
	systray.Run(a.bereit, a.abbruch)
}

func (a *App) bereit() {
	systray.SetIcon(symbole.Rot)
	systray.SetTitle("Rosenweg-Agent")
	systray.SetTooltip("Rosenweg-Agent: getrennt")
	kopf := systray.AddMenuItem("Rosenweg-Agent", "")
	kopf.Disable()
	a.mVersion = systray.AddMenuItem("Version "+a.Version, "")
	a.mVersion.Disable()
	a.mRechner = systray.AddMenuItem("Rechner: …", "")
	a.mRechner.Disable()
	systray.AddSeparator()
	a.mStatus = systray.AddMenuItem("Status: …", "")
	a.mStatus.Disable()
	a.mDetail = systray.AddMenuItem("", "")
	a.mDetail.Disable()
	a.mLetzte = systray.AddMenuItem("Letzte Meldung an den Server: …", "")
	a.mLetzte.Disable()
	systray.AddSeparator()
	a.mHilfe = systray.AddMenuItem("Technik kontaktieren / Problem melden …", "Eine kurze Nachricht an die Technik")
	a.mHilfe.Hide() // erst wenn der Dienst die Funktion anbietet
	systray.AddSeparator()
	ende := systray.AddMenuItem("Symbol beenden", "Bis zur nächsten Anmeldung")
	a.anzeigen()

	go a.verbindungsschleife()
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				a.anzeigen()
			case <-a.ctx.Done():
				return
			}
		}
	}()
	go func() {
		for {
			select {
			case <-a.mHilfe.ClickedCh:
				go a.hilfeFenster()
			case <-ende.ClickedCh:
				systray.Quit()
				return
			case <-a.ctx.Done():
				return
			}
		}
	}()
}

// anzeigen setzt Symbol und Menü aus dem Stand.
func (a *App) anzeigen() {
	a.mu.Lock()
	st, getrennt, hilfe := a.status, a.getrennt, a.hilfe
	a.mu.Unlock()
	jetzt := time.Now()
	zustand, zeile := ipc.Getrennt, getrennt
	if st != nil && getrennt == "" {
		zustand, zeile = ipc.Bewerten(*st, jetzt)
	}
	switch zustand {
	case ipc.Verbunden:
		systray.SetIcon(symbole.Gruen)
		a.mStatus.SetTitle("Status: verbunden")
	case ipc.Probleme:
		systray.SetIcon(symbole.Gelb)
		a.mStatus.SetTitle("Status: Probleme")
	default:
		systray.SetIcon(symbole.Rot)
		a.mStatus.SetTitle("Status: getrennt")
	}
	systray.SetTooltip(kurz("Rosenweg-Agent: "+zustand, 120))
	if zustand == ipc.Verbunden {
		a.mDetail.Hide()
	} else {
		a.mDetail.SetTitle(kurz(zeile, 90))
		a.mDetail.SetTooltip(zeile)
		a.mDetail.Show()
	}
	if st != nil {
		a.mRechner.SetTitle("Rechner: " + st.Rechner)
		a.mLetzte.SetTitle("Letzte Meldung an den Server: " + ipc.Vor(st.LetzteMeldung, jetzt))
		if st.Version != "" {
			a.mVersion.SetTitle("Agent-Version " + st.Version + " · Symbol " + a.Version)
		}
	} else if h, err := os.Hostname(); err == nil {
		a.mRechner.SetTitle("Rechner: " + h)
	}
	if hilfe {
		a.mHilfe.Show()
	} else {
		a.mHilfe.Hide()
	}
}

func kurz(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// verbindungsschleife hält die Verbindung zum Dienst und verteilt, was kommt.
func (a *App) verbindungsschleife() {
	pause := 2 * time.Second
	ohneDienst := 0
	for a.ctx.Err() == nil {
		c, err := ipc.Verbinden(a.ctx, dienst.Name)
		if err != nil {
			if errors.Is(err, ipc.ErrKeinDienst) {
				// Nach „rosenweg-agent entfernen": Symbol räumt sich selbst weg.
				if ohneDienst++; ohneDienst >= 3 {
					a.Log.Info("Den Dienst gibt es nicht mehr — Tray beendet sich")
					systray.Quit()
					return
				}
			} else {
				ohneDienst = 0
			}
			a.mu.Lock()
			a.getrennt, a.conn = "Keine Verbindung zum Rosenweg-Dienst: "+err.Error(), nil
			a.mu.Unlock()
			a.anzeigen()
			a.schlafen(pause)
			if pause < 30*time.Second {
				pause *= 2
			}
			continue
		}
		pause, ohneDienst = 2*time.Second, 0
		a.Log.Info("Verbunden mit dem Dienst (Hilfe: %v, Bild: %v)", c.Hilfe, c.Bild)
		a.mu.Lock()
		a.getrennt, a.conn, a.hilfe, a.bild = "", c, c.Hilfe, c.Bild
		a.mu.Unlock()
		a.anzeigen()
		a.lesen(c)
		c.Schliessen()
		a.mu.Lock()
		a.getrennt, a.conn = "Die Verbindung zum Dienst ist abgebrochen.", nil
		a.mu.Unlock()
		a.anzeigen()
		a.schlafen(pause)
	}
}

func (a *App) schlafen(d time.Duration) {
	select {
	case <-time.After(d):
	case <-a.ctx.Done():
	}
}

func (a *App) lesen(c *ipc.Verbindung) {
	for a.ctx.Err() == nil {
		c.Frist(100 * time.Second) // der Dienst meldet sich alle 30 s
		n, err := c.Lesen()
		if err != nil {
			a.Log.Warnung("Verbindung zum Dienst: %v", err)
			return
		}
		switch n.T {
		case "status":
			st := *n.Status
			a.mu.Lock()
			a.status = &st
			a.mu.Unlock()
			a.anzeigen()
		case "ankuendigung":
			a.ankuendigen(*n.Ankuendigung)
		case "hilfe_antwort":
			select {
			case a.antwort <- n:
			default:
			}
		}
	}
}

// ankuendigen zeigt das Fenster mit Countdown (ein Fenster je Art; eine neuere
// Ankündigung derselben Art ersetzt das alte).
func (a *App) ankuendigen(k ipc.Ankuendigung) {
	if time.Until(k.Ende) < -90*time.Second {
		return
	}
	a.mu.Lock()
	if a.zuletzt[k.Art] == k.ID {
		a.mu.Unlock()
		return
	}
	a.zuletzt[k.Art] = k.ID
	if zu := a.fenster[k.Art]; zu != nil {
		zu()
	}
	ctx, zu := context.WithCancel(a.ctx)
	a.fenster[k.Art] = zu
	a.mu.Unlock()

	text := Ankuendigungstext(k)
	gesamt := int(time.Until(k.Ende).Seconds())
	if gesamt < 1 {
		gesamt = 1
	}
	go func() {
		defer zu()
		_, _, err := laufen(ctx, skriptAnkuendigung, map[string]any{
			"titel": k.Titel, "text": text, "ende": k.Ende.Unix(), "gesamt": gesamt,
		}, k.Ende.Add(2*time.Minute))
		if err != nil && ctx.Err() == nil {
			a.Log.Warnung("Ankündigung %s: %v", k.Art, err)
		}
	}()
}

// Ankuendigungstext: was im Fenster steht, mit dem Text der Technik darunter.
func Ankuendigungstext(k ipc.Ankuendigung) string {
	var t string
	switch k.Art {
	case "neustart":
		t = "Dieser Rechner startet gleich neu.\nBitte speichern Sie jetzt Ihre Arbeit und schliessen Sie Ihre Programme."
	case "abmelden":
		t = "Sie werden gleich abgemeldet.\nBitte speichern Sie jetzt Ihre Arbeit."
	case "netzstart_einmal":
		t = "Dieser Rechner startet für die Datensicherung neu und steht danach eine Weile nicht zur Verfügung.\nBitte speichern Sie jetzt Ihre Arbeit."
	}
	if k.Text != "" {
		t += "\n\nMitteilung der Technik:\n" + k.Text
	}
	return t
}

func (a *App) hilfeFenster() {
	a.mu.Lock()
	if a.offen || a.conn == nil {
		a.mu.Unlock()
		return
	}
	a.offen = true
	c, bild := a.conn, a.bild
	rechner := ""
	if a.status != nil {
		rechner = a.status.Rechner
	}
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.offen = false; a.mu.Unlock() }()

	aus, code, err := laufen(a.ctx, skriptHilfe, map[string]any{"rechner": rechner, "bild": bild}, time.Now().Add(15*time.Minute))
	if err != nil || code != 0 || len(aus) == 0 {
		if err != nil && code != 3 {
			a.Log.Warnung("Hilfe-Fenster: %v", err)
		}
		return
	}
	var e struct {
		Text       string `json:"text"`
		Bild       string `json:"bild"`
		Bestaetigt bool   `json:"bestaetigt"`
	}
	roh, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(aus)))
	if err == nil {
		err = json.Unmarshal(roh, &e)
	}
	var jpg []byte
	if err == nil && e.Bild != "" {
		jpg, err = base64.StdEncoding.DecodeString(e.Bild)
	}
	if err != nil {
		a.hinweis("Technik kontaktieren", "Die Eingabe konnte nicht gelesen werden.", true)
		return
	}
	// Ein Bild geht nur mit, wenn es die Person im Fenster bestätigt hat
	// (das Skript setzt "bestaetigt" nur dann) — und der Dienst prüft es noch einmal.
	for len(a.antwort) > 0 {
		<-a.antwort
	}
	if err := c.HilfeSenden(e.Text, jpg, e.Bestaetigt && len(jpg) > 0); err != nil {
		a.hinweis("Technik kontaktieren", "Die Meldung konnte nicht abgeschickt werden. Bitte rufen Sie die Technik an.", true)
		return
	}
	select {
	case n := <-a.antwort:
		a.hinweis("Technik kontaktieren", n.Text, !n.OK)
	case <-time.After(90 * time.Second):
		a.hinweis("Technik kontaktieren", "Der Dienst hat nicht geantwortet. Bitte rufen Sie die Technik an.", true)
	case <-a.ctx.Done():
	}
}

func (a *App) hinweis(titel, text string, fehler bool) {
	if _, _, err := laufen(a.ctx, skriptHinweis, map[string]any{"titel": titel, "text": text, "fehler": fehler}, time.Now().Add(10*time.Minute)); err != nil {
		a.Log.Warnung("Hinweis: %v", err)
	}
}

// laufen führt ein Skript mit powershell.exe aus und liefert stdout und den
// Exitcode. Das Skript bekommt seine Daten nur über ROSENWEG_DATEN.
func laufen(ctx context.Context, skript string, daten any, spaetestens time.Time) ([]byte, int, error) {
	args, err := Argumente(skript)
	if err != nil {
		return nil, -1, err
	}
	d, err := Daten(daten)
	if err != nil {
		return nil, -1, err
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, -1, err
	}
	ctx, abbruch := context.WithDeadline(ctx, spaetestens)
	defer abbruch()
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), args...)
	cmd.Env = append(os.Environ(), "ROSENWEG_DATEN="+d)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var aus, fehler bytes.Buffer
	cmd.Stdout, cmd.Stderr = &aus, &fehler
	err = cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	if err != nil && code != 3 {
		return aus.Bytes(), code, fmt.Errorf("powershell: %v %s", err, kurz(fehler.String(), 300))
	}
	return aus.Bytes(), code, nil
}
