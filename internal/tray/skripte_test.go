// SPDX-License-Identifier: GPL-3.0-or-later

package tray

import (
	"strings"
	"testing"
)

func TestSkripte(t *testing.T) {
	for name, s := range map[string]string{"ankuendigung": skriptAnkuendigung, "hilfe": skriptHilfe, "hinweis": skriptHinweis} {
		a, err := Argumente(s)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(a[len(a)-1]) < 100 {
			t.Errorf("%s: leer?", name)
		}
		if strings.Count(s, "{") != strings.Count(s, "}") || strings.Count(s, "(") != strings.Count(s, ")") {
			t.Errorf("%s: Klammern passen nicht", name)
		}
	}
}

func TestDatenMitUmlauten(t *testing.T) {
	d, err := Daten(map[string]string{"text": "Grüsse \"x\" $(rm)"})
	if err != nil || strings.ContainsAny(d, " \"$(") {
		t.Fatal(d, err)
	}
}
