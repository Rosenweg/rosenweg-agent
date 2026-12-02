#!/bin/bash
# Erzeugt die drei Status-Symbole (gruen/gelb/rot) fuer den Infobereich aus
# dem Rosenweg-Agent-Logo: Haus mit Rose auf rotem Grund, rechts unten ein
# Status-Punkt mit weissem Rand und einem Zeichen (Haken / Ausrufezeichen /
# Kreuz) - damit man die Zustaende auch ohne Farbensehen unterscheidet.
# Braucht rsvg-convert und python3. Ergebnis (.ico mit 16/24/32/48 px, PNG
# eingebettet) wird mitversioniert; zur Laufzeit wird nichts erzeugt.
set -euo pipefail
cd "$(dirname "$0")"
logo=../logo/rosenweg-agent-winzig.svg
# Das Logo ohne seinen Puls-Punkt (die letzten drei Elemente vor </svg>).
grund="$(grep -v -e '<circle cx="790"' -e 'translate(640.0 650.0)' "$logo" | grep -v '</svg>')"
punkt() { # farbe zeichen
    cat <<SVG
  <circle cx="740" cy="740" r="290" fill="#FFFFFF"/>
  <circle cx="740" cy="740" r="250" fill="$1"/>
  $2
</svg>
SVG
}
haken='<path d="M620 745 L705 830 L870 650" fill="none" stroke="#FFFFFF" stroke-width="70" stroke-linecap="round" stroke-linejoin="round"/>'
ausruf='<path d="M740 600 V760" stroke="#FFFFFF" stroke-width="72" stroke-linecap="round"/><circle cx="740" cy="860" r="40" fill="#FFFFFF"/>'
kreuz='<path d="M630 630 L850 850 M850 630 L630 850" stroke="#FFFFFF" stroke-width="70" stroke-linecap="round"/>'
{ echo "$grund"; punkt '#2E7D32' "$haken"; } > gruen.svg
{ echo "$grund"; punkt '#E08A00' "$ausruf"; } > gelb.svg
{ echo "$grund"; punkt '#C62828' "$kreuz"; } > rot.svg
for f in gruen gelb rot; do
    for g in 16 24 32 48; do rsvg-convert -w $g -h $g "$f.svg" -o "/tmp/tray-$f-$g.png"; done
    python3 -I - "$f" <<'PY'
import struct, sys
f = sys.argv[1]
gr = [16, 24, 32, 48]
bilder = [open(f"/tmp/tray-{f}-{g}.png", "rb").read() for g in gr]
kopf = struct.pack("<HHH", 0, 1, len(gr))
off = 6 + 16 * len(gr)
eintraege = b""
for g, b in zip(gr, bilder):
    eintraege += struct.pack("<BBBBHHII", g, g, 0, 0, 1, 32, len(b), off)
    off += len(b)
open(f"{f}.ico", "wb").write(kopf + eintraege + b"".join(bilder))
PY
done
rm -f /tmp/tray-*.png
