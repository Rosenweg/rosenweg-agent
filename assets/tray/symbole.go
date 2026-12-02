// SPDX-License-Identifier: GPL-3.0-or-later

// Package symbole enthält die Symbole des Tray-Programms (gebaut mit
// bauen.sh aus dem Rosenweg-Agent-Logo).
package symbole

import _ "embed"

//go:embed gruen.ico
var Gruen []byte

//go:embed gelb.ico
var Gelb []byte

//go:embed rot.ico
var Rot []byte
