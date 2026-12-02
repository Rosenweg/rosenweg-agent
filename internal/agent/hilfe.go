// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Rosenweg/rosenweg-agent/internal/ipc"
	"github.com/Rosenweg/rosenweg-agent/internal/protokoll"
)

// Wege für Hilfemeldungen (Schalter "hilfe" in agent.json).
const (
	HilfeAus      = ""         // Vorgabe: die Funktion ist im Tray nicht sichtbar
	HilfeMeldung  = "meldung"  // vorhandener Weg: Meldung im Lebenszeichen, nur Text
	HilfeEndpunkt = "endpunkt" // POST /stations/v2/hilfe — Vorschlag, die API hat ihn noch nicht
)

// HilfeSenke gibt dem ipc.Hub den Weg, den der Schalter vorgibt (nil = aus).
func (a *Agent) HilfeSenke() ipc.HilfeSenke {
	switch a.Hilfe {
	case HilfeMeldung:
		return a.hilfeAlsMeldung
	case HilfeEndpunkt:
		return a.hilfeAnEndpunkt
	}
	return nil
}

// BildMoeglich: nimmt der gewählte Weg ein Bildschirmfoto an?
func (a *Agent) BildMoeglich() bool { return a.Hilfe == HilfeEndpunkt }

// hilfeAlsMeldung: die Meldung geht mit dem nächsten Lebenszeichen als
// Meldung "hilfe-angefordert" an die API, die sie unter /stationen als
// Ereignis der Station zeigt (Inventar und Rechnername hängen am selben
// Lebenszeichen). Ein Bild gibt es auf diesem Weg nicht.
func (a *Agent) hilfeAlsMeldung(_ context.Context, benutzer, text string, _ []byte) error {
	t := strings.TrimSpace("Von " + benutzer + ": " + strings.ReplaceAll(text, "\n", " "))
	for len(t) > 480 { // die API schneidet bei 500
		_, n := utf8.DecodeLastRuneInString(t)
		t = t[:len(t)-n]
	}
	a.mu.Lock()
	if len(a.hilfeWarte) >= 5 {
		a.mu.Unlock()
		return ipc.NutzerFehler("Es warten schon mehrere Meldungen auf die Übertragung. Bitte rufen Sie die Technik an.")
	}
	a.hilfeWarte = append(a.hilfeWarte, protokoll.Meldung{Art: "hilfe-angefordert", Text: t})
	a.mu.Unlock()
	select {
	case a.weckKanal() <- struct{}{}:
	default:
	}
	return nil
}

// hilfeAnEndpunkt: eigener Endpunkt mit Text, Bild und Rechnerdaten. Wird nur
// benutzt, wenn die API ihn hat (Vorschlag: docs/protokoll-v2.md, Abschnitt
// „Hilfe anfordern").
func (a *Agent) hilfeAnEndpunkt(ctx context.Context, benutzer, text string, bild []byte) error {
	tok := a.tokenLesen()
	if tok == "" {
		return ipc.NutzerFehler("Dieser Rechner ist gerade nicht mit dem Server verbunden. Bitte rufen Sie die Technik an.")
	}
	inv, _ := a.P.Inventar(ctx, false)
	h := protokoll.HilfeAnfrage{Protokoll: protokoll.Version, Agent: a.info(), Benutzer: benutzer, Text: text,
		BildJPEG: bild, Rechner: protokoll.KurzdatenAus(inv)}
	if err := a.Client.Hilfe(ctx, tok, h); err != nil {
		a.Log.Warnung("Hilfemeldung gescheitert: %v", err)
		return fmt.Errorf("hilfe: %w", err)
	}
	a.Log.Info("Hilfemeldung von %s angenommen (Bild: %v)", benutzer, bild != nil)
	return nil
}
