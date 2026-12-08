// SPDX-License-Identifier: GPL-3.0-or-later

package ipc

import (
	"context"
	"errors"
	"sync"
	"time"
)

// HilfeSenke nimmt eine geprüfte Hilfemeldung entgegen und gibt sie an die
// Verwaltung weiter (Agent). benutzer ist, was der Dienst über die Sitzung
// des Trays weiss — nicht, was der Tray behauptet.
type HilfeSenke func(ctx context.Context, benutzer, text string, bild []byte) error

// Hub verteilt Status und Ankündigungen an die verbundenen Tray-Programme
// und nimmt Hilfemeldungen an. Er kennt keine Pipe und ist überall testbar.
type Hub struct {
	// Hilfe: nil = „Problem melden" ist ausgeschaltet (Schalter "hilfe" in
	// agent.json). BildErlaubt: das Ziel kann Bilder aufnehmen.
	Hilfe       HilfeSenke
	BildErlaubt bool
	Jetzt       func() time.Time

	mu      sync.Mutex
	status  Status
	ank     map[int64]Ankuendigung
	naechst int64
	abos    map[*Abo]struct{}
	hilfen  []time.Time // Zeitpunkte angenommener Meldungen (letzte Stunde)
}

// Abo ist ein verbundener Tray. Der Server liest C und schreibt auf die Pipe.
type Abo struct {
	Sitzung  uint32
	Benutzer string
	C        chan Nachricht

	hub   *Hub
	letzt time.Time // letzte Hilfemeldung dieses Trays
}

func (h *Hub) jetzt() time.Time {
	if h.Jetzt != nil {
		return h.Jetzt()
	}
	return time.Now()
}

// SetzeStatus merkt den Stand und schickt ihn allen.
func (h *Hub) SetzeStatus(s Status) {
	s.Jetzt = h.jetzt()
	h.mu.Lock()
	h.status = s
	h.mu.Unlock()
	h.verteilen(Nachricht{T: "status", Status: &s})
}

// Stand gibt den zuletzt gesetzten Status zurück.
func (h *Hub) Stand() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.status
}

// Ankuendigen schickt die Vorwarnung an alle Trays und merkt sie, damit ein
// Tray, der sich später verbindet (Anmeldung nach der Ankündigung), sie auch
// noch sieht. Zurück: die Sitzungen, in denen ein Tray sie bekommen hat.
func (h *Hub) Ankuendigen(a Ankuendigung) ([]uint32, error) {
	a, err := AnkuendigungPruefen(a)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.aufraeumen()
	h.naechst++
	a.ID = h.naechst
	if h.ank == nil {
		h.ank = map[int64]Ankuendigung{}
	}
	// Eine neue Ankündigung derselben Art ersetzt die alte (Neustart in
	// 5 min, dann nochmal in 2 min: ein Fenster, nicht zwei).
	for id, x := range h.ank {
		if x.Art == a.Art {
			delete(h.ank, id)
		}
	}
	h.ank[a.ID] = a
	h.mu.Unlock()
	return h.verteilen(Nachricht{T: "ankuendigung", Ankuendigung: &a}), nil
}

// aufraeumen wirft Ankündigungen weg, deren Zeit vorbei ist (mit Zugabe, damit
// „startet jetzt neu" noch eine Weile steht). Aufrufer hält mu.
func (h *Hub) aufraeumen() {
	grenze := h.jetzt().Add(-2 * time.Minute)
	for id, a := range h.ank {
		if a.Ende.Before(grenze) {
			delete(h.ank, id)
		}
	}
}

// Abonnieren meldet einen Tray an und legt ihm sofort den Stand und die
// noch laufenden Ankündigungen in den Kanal.
func (h *Hub) Abonnieren(sitzung uint32, benutzer string) *Abo {
	a := &Abo{Sitzung: sitzung, Benutzer: benutzer, C: make(chan Nachricht, 16), hub: h}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.abos == nil {
		h.abos = map[*Abo]struct{}{}
	}
	h.abos[a] = struct{}{}
	h.aufraeumen()
	st := h.status
	if st.Version != "" {
		st.Jetzt = h.jetzt()
		a.C <- Nachricht{T: "status", Status: &st}
	}
	for _, k := range h.ank {
		k := k
		a.C <- Nachricht{T: "ankuendigung", Ankuendigung: &k}
	}
	return a
}

// Schliessen meldet den Tray ab.
func (a *Abo) Schliessen() {
	a.hub.mu.Lock()
	delete(a.hub.abos, a)
	a.hub.mu.Unlock()
}

// Anzahl der verbundenen Trays.
func (h *Hub) Anzahl() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.abos)
}

func (h *Hub) verteilen(n Nachricht) []uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	var sitzungen []uint32
	for a := range h.abos {
		select {
		case a.C <- n:
			sitzungen = append(sitzungen, a.Sitzung)
		default: // ein Tray, der nicht liest, hält niemanden auf
		}
	}
	return sitzungen
}

// NutzerFehler ist ein Fehler, dessen Text die Person vor dem Bildschirm
// lesen darf.
type NutzerFehler string

func (e NutzerFehler) Error() string { return string(e) }

// HilfeAnnehmen prüft und leitet eine Hilfemeldung weiter. Die Antwort geht an
// den Tray zurück. Grenzen: ein Tray höchstens eine je Minute, alle zusammen
// höchstens MaxHilfeProStd je Stunde.
func (h *Hub) HilfeAnnehmen(ctx context.Context, a *Abo, text string, bild []byte, bestaetigt bool) Nachricht {
	nein := func(t string) Nachricht { return Nachricht{T: "hilfe_antwort", Text: t} }
	if h.Hilfe == nil {
		return nein("Die Hilfe-Funktion ist auf diesem Rechner noch nicht freigeschaltet.")
	}
	text, bild, err := HilfePruefen(text, bild, bestaetigt, h.BildErlaubt)
	if err != nil {
		return nein(err.Error())
	}
	jetzt := h.jetzt()
	h.mu.Lock()
	if !a.letzt.IsZero() && jetzt.Sub(a.letzt) < AbstandHilfe {
		h.mu.Unlock()
		return nein("Bitte warten Sie eine Minute, bevor Sie eine weitere Meldung senden.")
	}
	var neu []time.Time
	for _, t := range h.hilfen {
		if jetzt.Sub(t) < time.Hour {
			neu = append(neu, t)
		}
	}
	if len(neu) >= MaxHilfeProStd {
		h.hilfen = neu
		h.mu.Unlock()
		return nein("Von diesem Rechner kamen in der letzten Stunde schon mehrere Meldungen. Bitte rufen Sie die Technik an.")
	}
	h.hilfen = append(neu, jetzt)
	a.letzt = jetzt
	h.mu.Unlock()

	if err := h.Hilfe(ctx, a.Benutzer, text, bild); err != nil {
		var nf NutzerFehler
		if errors.As(err, &nf) {
			return nein(string(nf))
		}
		return nein("Die Meldung konnte nicht abgeschickt werden. Bitte rufen Sie die Technik an.")
	}
	m := "Danke, Ihre Meldung ist bei der Technik angekommen."
	if bild != nil {
		m = "Danke, Ihre Meldung mit dem Bildschirmfoto ist bei der Technik angekommen."
	}
	return Nachricht{T: "hilfe_antwort", OK: true, Text: m}
}
