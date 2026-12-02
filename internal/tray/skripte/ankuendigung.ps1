# Vorwarnung mit Countdown (Neustart, Abmeldung, Sicherung). Daten kommen
# Base64-kodiert (UTF-8, JSON) in ROSENWEG_DATEN: titel, text, ende (Unix-
# sekunden), gesamt (Sekunden von Beginn bis Ende). Der Text wird nur als
# Text angezeigt, nie als Befehl ausgewertet.
$ErrorActionPreference = 'Stop'
$d = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:ROSENWEG_DATEN)) | ConvertFrom-Json
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type -Namespace RW -Name D -MemberDefinition '[System.Runtime.InteropServices.DllImport("user32.dll")] public static extern bool SetProcessDPIAware();'
[void][RW.D]::SetProcessDPIAware()
[System.Windows.Forms.Application]::EnableVisualStyles()
$ende = [DateTimeOffset]::FromUnixTimeSeconds([long]$d.ende).LocalDateTime
$gesamt = [Math]::Max(1, [double]$d.gesamt)
$rot = [Drawing.Color]::FromArgb(211, 47, 47)
$f = New-Object Windows.Forms.Form
$f.Text = 'Technik Rosenweg'; $f.TopMost = $true; $f.StartPosition = 'CenterScreen'
$f.FormBorderStyle = 'FixedDialog'; $f.MaximizeBox = $false; $f.MinimizeBox = $false
$f.ClientSize = New-Object Drawing.Size(560, 350); $f.BackColor = [Drawing.Color]::White
$kopf = New-Object Windows.Forms.Label
$kopf.Text = '  ' + $d.titel; $kopf.Dock = 'Top'; $kopf.Height = 64; $kopf.BackColor = $rot
$kopf.ForeColor = [Drawing.Color]::White; $kopf.TextAlign = 'MiddleLeft'
$kopf.Font = New-Object Drawing.Font('Segoe UI', 16, [Drawing.FontStyle]::Bold)
$t = New-Object Windows.Forms.Label
$t.Text = $d.text; $t.Location = New-Object Drawing.Point(24, 80); $t.Size = New-Object Drawing.Size(512, 110)
$t.Font = New-Object Drawing.Font('Segoe UI', 12)
$z = New-Object Windows.Forms.Label
$z.Location = New-Object Drawing.Point(24, 196); $z.Size = New-Object Drawing.Size(512, 64); $z.TextAlign = 'MiddleCenter'
$z.Font = New-Object Drawing.Font('Segoe UI', 32, [Drawing.FontStyle]::Bold); $z.ForeColor = $rot
$b = New-Object Windows.Forms.ProgressBar
$b.Location = New-Object Drawing.Point(24, 270); $b.Size = New-Object Drawing.Size(512, 14); $b.Maximum = 1000
$ok = New-Object Windows.Forms.Button
$ok.Text = 'Verstanden'; $ok.Location = New-Object Drawing.Point(400, 302); $ok.Size = New-Object Drawing.Size(136, 34)
$ok.Add_Click({ $f.Close() })
$f.AcceptButton = $ok
$f.Controls.AddRange(@($kopf, $t, $z, $b, $ok))
$tick = New-Object Windows.Forms.Timer
$tick.Interval = 500
$tick.Add_Tick({
    $rest = ($ende - (Get-Date)).TotalSeconds
    if ($rest -le 0) {
        $z.Text = 'Jetzt'; $b.Value = 1000
        if ($rest -lt -90) { $f.Close() }   # nach 90 s weg (auch wenn der Neustart abgebrochen wurde)
    } else {
        $z.Text = '{0:00}:{1:00}' -f [int][Math]::Floor($rest / 60), [int][Math]::Floor($rest % 60)
        $b.Value = [int][Math]::Max(0, [Math]::Min(1000, 1000 * (1 - $rest / $gesamt)))
    }
})
$f.Add_Shown({ $f.Activate(); try { [System.Media.SystemSounds]::Exclamation.Play() } catch {} })
$tick.Start()
[void]$f.ShowDialog()
