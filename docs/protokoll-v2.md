# Stationen-Protokoll v2

JSON über HTTPS, nur vom Gerät zur API. Basis `https://www.rosenweg4303.ch/api`.
Umsetzung der API: Website `api/routes/stationen-v2.js` (Routen),
`api/lib/stationprotokoll.js` (Prüfungen, getestet in
`api/test/stationprotokoll.test.js`). Felder heissen hier wie dort; wer eines
ändert, ändert beide Seiten und `internal/protokoll/protokoll.go`.

## Anmelden (Windows, Kerberos)

```
POST /stations/v2/anmelden
Authorization: Negotiate <SPNEGO-Token, Base64>
{ "protokoll": 2, "agent": {…}, "inventar": {…} }

200 { "protokoll": 2, "station_id": "win11-1", "token": "rw_station_<64 hex>", "intervall_sekunden": 120 }
401 + WWW-Authenticate: Negotiate   kein/ungültiges Ticket, Wiederholung ("grund" sagt warum)
403  kein Computerkonto, fremder Realm, nicht aus dem Hausnetz, auf /stationen entfernt
404  Rechner steht nicht auf /stationen (auch nach AD-Abgleich nicht)
409  Name gehört einer Station anderer Art (z. B. Linux)
503  Kerberos in der API nicht eingerichtet
```

403/404/409 sind endgültig: der Agent fragt danach nur noch stündlich und hebt
eine eigene Sperre auf.

Linux-Stationen melden sich nicht an — sie haben ihr Token aus `install.sh`.

## Lebenszeichen

```
POST /stations/v2/lebenszeichen
Authorization: Bearer rw_station_…
{
  "protokoll": 2,
  "agent": { "name": "rosenweg-agent", "version": "0.1.0", "plattform": "windows",
             "arch": "amd64", "modus": "voll" },
  "inventar": { … siehe unten … },
  "quittungen": [ { "id": 12, "ergebnis": "ok", "text": "Neustart in 5 min" } ],
  "meldungen":  [ { "art": "sperre-an", "text": "Anschluss gewechselt" } ]
}

200 {
  "ok": true, "protokoll": 2, "station_id": "win11-1",
  "intervall_sekunden": 120,
  "gesperrt": false, "sperr_grund": null,
  "modus": "voll",
  "befehle": [ { "id": 13, "art": "nachricht", "parameter": { "text": "…" },
                 "gueltig_bis": "2026-11-27T10:00:00.000Z" } ]
}
401  Token ungültig -> Windows: neu anmelden; Linux: Station entfernt?
400  protokoll ≠ 2 oder Plattform passt nicht zur Station (windows ↔ role windows,
     linux ↔ desktop/laptop/display)
```

- `agent.modus = "parallel"`: nur zusehen. Die API speichert das Inventar in
  `agent_inventar`, lässt `last_state`/`last_seen_at` dem alten Bash-Agenten
  und liefert keine Befehle; der Agent setzt keine Sperre um. Für die
  Umstellung der Linux-Stationen.
- `meldungen.art`: Kleinbuchstaben, Ziffern, Bindestrich; landet als
  Ereignis `agent-<art>` auf /stationen.
- Quittungen nur für abgeholte, noch offene Befehle der eigenen Station.

### Inventar

| Feld | Typ | Anmerkung |
|---|---|---|
| `hostname` | Text ≤ 63 | |
| `betriebssystem` | `{name, version, build, kernel}` | Windows 11 heisst in der Registry „Windows 10" — der Agent korrigiert an der Build-Nummer |
| `laufzeit_sekunden` | Zahl | Doppel-Erkennung rechnet daraus die Startzeit |
| `personen[]` | `{name, sitzung, zustand: aktiv\|getrennt\|andere}` | ≤ 20 |
| `netz[]` | `{name, mac, art: kabel\|wlan\|andere, verbunden, standard, ipv4[], ipv6[]}` | ≤ 16; `andere` = virtuell, nicht für den Anschluss-Wächter |
| `platten[]` | `{laufwerk, gesamt_bytes, frei_bytes}` | |
| `verschluesselung[]` | `{laufwerk, schutz: an\|aus\|unbekannt, zustand, prozent}` | BitLocker |
| `updates` | `{zuletzt, neustart_ausstehend, liste[{titel, datum, ok}], fehler}` | |
| `zusatz` | flaches Objekt, ≤ 30 Schlüssel `[a-z][a-z0-9_]*`, Text/Zahl/bool | `secure_boot`, `domaene`, `rolle`, `os_stationen`, `konfig` |

Was die API daraus ableitet und in `last_state` neben das Inventar legt
(damit Wächter und Seite wie bei v1 lesen): `station_id, hostname, ip,
os_version, uptime_seconds, disk_percent, ts, epoch, protokoll,
agent_version, plattform`.

## Befehle (Verwaltung)

```
GET    /stations/v2/admin/:id/befehle          letzte 30, mit Ergebnis
POST   /stations/v2/admin/:id/befehle          { "art": "...", "parameter": {...} }
DELETE /stations/v2/admin/:id/befehle/:bid     zurückziehen, solange unabgeholt
```

Nur Gruppe `technik`. Arten und Parameter:

| art | parameter | gültig |
|---|---|---|
| `nachricht` | `text` (Pflicht, ≤ 500) | 60 min |
| `abmelden` | `vorwarnung_sekunden` 30–900 (60), `text` | 15 min |
| `neustart` | `verzoegerung_sekunden` 60–3600 (300), `text` | 15 min |
| `netzstart_einmal` | `verzoegerung_sekunden` 60–3600 (120), `text` — nur Windows | 15 min |
| `sicherung_vorbereiten` | – — nur Windows | 15 min |
| `aktualisieren` | – — nur Windows | 15 min |
| `inventar` | – | 15 min |

Ergebnis: `ok`, `fehler`, `abgelehnt` (vom Agenten), `verfallen` (nie
abgeholt), `zurueckgezogen` (von Technik).

**`ok` heisst bei `neustart` und `netzstart_einmal`: geplant** (Text:
„Neustart in 5 min geplant"). Ob der Rechner wirklich neu startete, prüft der
Agent selbst: er merkt sich den Zeitpunkt (`neustart.json`) und vergleicht
beim ersten Lebenszeichen nach Ablauf (+2 min) die Startzeit des Rechners.
Lief er durch (abgebrochen mit `shutdown /a`, von einem Programm oder einer
Richtlinie), schickt er die Meldung `neustart-nicht-ausgefuehrt` („… für 12:05
geplant, der Rechner läuft seit 3 d weiter (abgebrochen?)"). Sie erscheint als
Ereignis `agent-neustart-nicht-ausgefuehrt` der Station; die Quittung selbst
bleibt `ok`, weil das Protokoll nachträglich keine Quittung ändert.

`aktualisieren` startet die geplante Aufgabe „Rosenweg-Agent aktualisieren"
(angelegt von `agent-installieren.ps1`) zehn Sekunden nach der Quittung; die
Aufgabe hält den Dienst an und tauscht die exe.

## Hilfe anfordern (Tray-Programm)

Das Tray-Programm kann eine Person am Rechner „Problem melden" lassen. Der
Dienst nimmt Text (und nur nach ausdrücklicher Bestätigung ein JPEG) über die
Pipe entgegen und gibt es an die API weiter. Welcher Weg, steht in
`agent.json` (`"hilfe"`):

| Wert | Weg | Stand |
|---|---|---|
| leer (Vorgabe) | aus, der Menüpunkt fehlt | — |
| `meldung` | Meldung `hilfe-angefordert` im Lebenszeichen (Text ≤ 480 Zeichen), die API schreibt sie als Ereignis `agent-hilfe-angefordert` an die Station | **vorhanden**, aber nur Text, kein Bild, keine Benachrichtigung der Technik (nur auf /stationen sichtbar) |
| `endpunkt` | `POST /stations/v2/hilfe` | **Vorschlag, die API hat ihn nicht** |

Die übrigen Wege der API passen nicht: `POST /api/reklamationen` (Reparatur-
Meldung mit Foto, WhatsApp- und Push-Meldung an die Technik) setzt eine
angemeldete Person der Website voraus (Login oder E-Mail-Code), die der Agent
nicht hat.

Vorschlag `POST /stations/v2/hilfe` (Bearer-Stationstoken, nur Hausnetz wie
`/lebenszeichen`):

```json
{ "protokoll": 2, "agent": {…}, "benutzer": "ROSENWEG\\anna",
  "text": "…≤ 1000 Zeichen…", "bild_jpeg": "<Base64, ≤ 2 MiB, optional>",
  "rechner": { "hostname", "betriebssystem", "laufzeit_sekunden", "ipv4", "frei_c_bytes", "personen" } }
→ { "ok": true, "id": 123 }
```

Die API sollte: den Text und das Bild prüfen (JPEG-Kopf, Grösse), je Station
höchstens wenige Meldungen je Stunde annehmen, ein Ereignis `hilfe-angefordert`
schreiben, das Bild wie bei `speichereReklamationsFoto` ablegen und die Technik
benachrichtigen (`notifyTechnik` und Web-Push wie bei einer neuen Reparatur-
Meldung, Kategorie `netzwerk`/`sonstige`, Standort = Stationsname). Der
Benutzername kommt vom Dienst aus der Windows-Sitzung der Pipe-Verbindung,
nicht vom Tray.

## Kopplung mit Geräte-Code (Vorschlag)

Für Geräte ohne Domäne und ohne Installer (Kiosk-Fernseher). Wie die
Kiosk-Kopplung, die gerade entsteht, nur unter v2 und für jede Art:

```
POST /stations/v2/kopplung   { token_hash, plattform, inventar }  -> { code, link, qr, gueltig_bis }
GET  /stations/v2/kopplung   Authorization: Bearer <eigenes Token> -> wartet | gekoppelt
```

Das Gerät erzeugt sein Token selbst und schickt nur den sha256; bestätigen
kann nur Technik auf /stationen. Siehe [umstellung.md](umstellung.md#kiosk-fernseher).
