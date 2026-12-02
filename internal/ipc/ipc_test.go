// SPDX-License-Identifier: GPL-3.0-or-later

package ipc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"
)

func jpegBytes(t *testing.T, b, h int) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, b, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestZeileLesen(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader("abc\r\nxyz\n"+strings.Repeat("a", 5000)+"\n"), 16)
	z, err := ZeileLesen(r, 100)
	if err != nil || string(z) != "abc" {
		t.Fatalf("%q %v", z, err)
	}
	z, err = ZeileLesen(r, 100)
	if err != nil || string(z) != "xyz" {
		t.Fatalf("%q %v", z, err)
	}
	if _, err = ZeileLesen(r, 100); err == nil {
		t.Fatal("zu lange Zeile muss scheitern")
	}
}

func TestBereinigen(t *testing.T) {
	got := Bereinigen("  Hallo\x00 \x1b[31mWelt‮\r\nzwei\t.  ", 100)
	if strings.ContainsAny(got, "\x00\x1b\r‮") || !strings.Contains(got, "Hallo") || !strings.Contains(got, "\nzwei") {
		t.Fatalf("%q", got)
	}
	if n := len([]rune(Bereinigen(strings.Repeat("ä", 900), 500))); n != 500 {
		t.Fatal(n)
	}
	if Bereinigen("a\xffb", 10) != "a?b" {
		t.Fatal("ungültiges UTF-8")
	}
}

func TestHilfePruefen(t *testing.T) {
	gut := jpegBytes(t, 40, 30)
	if _, _, err := HilfePruefen("kurz", nil, false, false); err == nil {
		t.Fatal("zu kurz")
	}
	if _, _, err := HilfePruefen(strings.Repeat("x", MaxHilfeText+1), nil, false, false); err == nil {
		t.Fatal("zu lang")
	}
	// Bild ohne Bestätigung oder ohne Erlaubnis: verworfen, nicht Fehler
	for _, c := range [][2]bool{{false, true}, {true, false}} {
		_, b, err := HilfePruefen("Der Drucker druckt nicht", gut, c[0], c[1])
		if err != nil || b != nil {
			t.Fatalf("%v: %v %v", c, b != nil, err)
		}
	}
	if _, b, err := HilfePruefen("Der Drucker druckt nicht", gut, true, true); err != nil || b == nil {
		t.Fatal("gutes Bild muss durch", err)
	}
	for name, bild := range map[string][]byte{
		"png":       append([]byte{0x89, 'P', 'N', 'G'}, make([]byte, 50)...),
		"leer-jpeg": {0xFF, 0xD8, 0xFF, 0xE0, 0, 0},
		"gross":     append(append([]byte{}, gut...), make([]byte, MaxBild)...),
		"riesig":    jpegBytes(t, MaxBildKante+1, 8),
	} {
		if _, _, err := HilfePruefen("Der Drucker druckt nicht", bild, true, true); err == nil {
			t.Errorf("%s muss abgelehnt werden", name)
		}
	}
}

func TestBewerten(t *testing.T) {
	jetzt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	ok := Status{LetzteMeldung: jetzt.Add(-time.Minute), LetzterOK: true, Intervall: 120}
	faelle := []struct {
		name string
		s    Status
		soll string
	}{
		{"ok", ok, Verbunden},
		{"nie", Status{}, Getrennt},
		{"alt", Status{LetzteMeldung: jetzt.Add(-20 * time.Minute), LetzterOK: true}, Getrennt},
		{"verspaetet", Status{LetzteMeldung: jetzt.Add(-8 * time.Minute), LetzterOK: true, Intervall: 120}, Probleme},
		{"fehler", Status{LetzteMeldung: jetzt.Add(-time.Minute), LetzterOK: false, Fehler: "x"}, Probleme},
		{"gesperrt", func() Status { s := ok; s.Gesperrt = true; return s }(), Probleme},
		{"warnung", func() Status { s := ok; s.Warnung = "w"; return s }(), Probleme},
		{"abgewiesen", func() Status { s := ok; s.Abgewiesen = true; return s }(), Getrennt},
	}
	for _, f := range faelle {
		if z, _ := Bewerten(f.s, jetzt); z != f.soll {
			t.Errorf("%s: %s statt %s", f.name, z, f.soll)
		}
	}
}

func TestHubAnkuendigung(t *testing.T) {
	jetzt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	h := &Hub{Jetzt: func() time.Time { return jetzt }}
	a1 := h.Abonnieren(2, "D\\a")
	s, err := h.Ankuendigen(Ankuendigung{Art: "neustart", Titel: "T", Text: "x\x00y", Ende: jetzt.Add(5 * time.Minute)})
	if err != nil || len(s) != 1 || s[0] != 2 {
		t.Fatal(s, err)
	}
	if m := <-a1.C; m.Ankuendigung.Text != "xy" || m.Ankuendigung.ID != 1 {
		t.Fatalf("%+v", m.Ankuendigung)
	}
	if _, err := h.Ankuendigen(Ankuendigung{Art: "rm -rf"}); err == nil {
		t.Fatal("unbekannte Art")
	}
	// später angemeldet: bekommt die laufende Ankündigung
	a2 := h.Abonnieren(3, "D\\b")
	if m := <-a2.C; m.T != "ankuendigung" {
		t.Fatalf("%+v", m)
	}
	// Ersatz derselben Art
	_, _ = h.Ankuendigen(Ankuendigung{Art: "neustart", Ende: jetzt.Add(time.Minute)})
	a3 := h.Abonnieren(4, "")
	if len(a3.C) != 1 {
		t.Fatal("nur die neueste Ankündigung je Art", len(a3.C))
	}
	// vorbei: weg
	jetzt = jetzt.Add(time.Hour)
	if a4 := h.Abonnieren(5, ""); len(a4.C) != 0 {
		t.Fatal("abgelaufene Ankündigung")
	}
	a1.Schliessen()
	if h.Anzahl() != 3 {
		t.Fatal(h.Anzahl())
	}
}

func TestHubHilfe(t *testing.T) {
	jetzt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var erhalten []string
	h := &Hub{Jetzt: func() time.Time { return jetzt }}
	a := h.Abonnieren(2, `ROSENWEG\anna`)
	ctx := context.Background()
	if m := h.HilfeAnnehmen(ctx, a, "Der Drucker druckt nicht", nil, false); m.OK {
		t.Fatal("ohne Schalter muss abgelehnt werden")
	}
	h.Hilfe = func(_ context.Context, wer, text string, bild []byte) error {
		erhalten = append(erhalten, wer+"|"+text)
		return nil
	}
	if m := h.HilfeAnnehmen(ctx, a, "Der Drucker druckt nicht", nil, false); !m.OK || len(erhalten) != 1 || !strings.HasPrefix(erhalten[0], `ROSENWEG\anna|`) {
		t.Fatalf("%+v %v", m, erhalten)
	}
	if m := h.HilfeAnnehmen(ctx, a, "Der Drucker druckt nicht", nil, false); m.OK {
		t.Fatal("zweite Meldung innert einer Minute")
	}
	// Obergrenze je Stunde, auch mit neuen Verbindungen
	n := 1
	for i := 0; i < 10; i++ {
		jetzt = jetzt.Add(2 * time.Minute)
		if h.HilfeAnnehmen(ctx, h.Abonnieren(2, "x"), "Der Drucker druckt nicht", nil, false).OK {
			n++
		}
	}
	if n != MaxHilfeProStd {
		t.Fatalf("%d angenommen", n)
	}
	// Fehler des Ziels: Nutzertext nur bei NutzerFehler
	jetzt = jetzt.Add(2 * time.Hour)
	h.Hilfe = func(context.Context, string, string, []byte) error { return errors.New("interne Details") }
	if m := h.HilfeAnnehmen(ctx, h.Abonnieren(2, "x"), "Der Drucker druckt nicht", nil, false); m.OK || strings.Contains(m.Text, "interne") {
		t.Fatalf("%+v", m)
	}
}
