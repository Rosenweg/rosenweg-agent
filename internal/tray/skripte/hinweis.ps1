# Einfacher Hinweis: titel, text, fehler (true = Fehlersymbol) in ROSENWEG_DATEN.
$ErrorActionPreference = 'Stop'
$d = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:ROSENWEG_DATEN)) | ConvertFrom-Json
Add-Type -AssemblyName System.Windows.Forms
$sym = if ($d.fehler) { 'Warning' } else { 'Information' }
[void][Windows.Forms.MessageBox]::Show([string]$d.text, [string]$d.titel, 'OK', $sym)
