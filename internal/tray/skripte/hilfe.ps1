# Fenster „Technik kontaktieren / Problem melden". Eingabe (Base64, UTF-8,
# JSON in ROSENWEG_DATEN): rechner, benutzer, bild (true = Bildschirmfoto
# anbieten). Ausgabe auf stdout (Base64, UTF-8, JSON): text, bild (JPEG,
# Base64, nur wenn die Person es angesehen und bestätigt hat), bestaetigt.
# Abbruch: Exitcode 3, keine Ausgabe. Das Bildschirmfoto entsteht nur auf
# Knopfdruck, bleibt im Speicher und wird verworfen, wenn die Person es nicht
# ausdrücklich mitschickt.
$ErrorActionPreference = 'Stop'
$d = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:ROSENWEG_DATEN)) | ConvertFrom-Json
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type -Namespace RW -Name D -MemberDefinition '[System.Runtime.InteropServices.DllImport("user32.dll")] public static extern bool SetProcessDPIAware();'
[void][RW.D]::SetProcessDPIAware()
[System.Windows.Forms.Application]::EnableVisualStyles()
$script:jpeg = $null
$script:antwort = $null
$rot = [Drawing.Color]::FromArgb(211, 47, 47)
function Neu($typ, $x, $y, $w, $h, $text) {
    $c = New-Object $typ
    $c.Location = New-Object Drawing.Point($x, $y); $c.Size = New-Object Drawing.Size($w, $h)
    if ($text) { $c.Text = $text }
    return $c
}
$f = New-Object Windows.Forms.Form
$f.Text = 'Technik kontaktieren'; $f.TopMost = $true; $f.StartPosition = 'CenterScreen'
$f.FormBorderStyle = 'FixedDialog'; $f.MaximizeBox = $false; $f.MinimizeBox = $false
$f.ClientSize = New-Object Drawing.Size(560, 330); $f.BackColor = [Drawing.Color]::White
$f.Font = New-Object Drawing.Font('Segoe UI', 10)
$kopf = Neu Windows.Forms.Label 0 0 560 56 ('  Problem melden – ' + $d.rechner)
$kopf.BackColor = $rot; $kopf.ForeColor = [Drawing.Color]::White; $kopf.TextAlign = 'MiddleLeft'
$kopf.Font = New-Object Drawing.Font('Segoe UI', 14, [Drawing.FontStyle]::Bold)
$fr = Neu Windows.Forms.Label 24 68 512 24 'Was ist das Problem? (ein, zwei Sätze genügen)'
$tb = Neu Windows.Forms.TextBox 24 94 512 110 ''
$tb.Multiline = $true; $tb.MaxLength = 1000; $tb.ScrollBars = 'Vertical'
$hin = Neu Windows.Forms.Label 24 210 512 36 'Die Technik sieht diesen Text, Ihren Namen und die Daten dieses Rechners (Name, Windows, Netz). Rufen Sie bei Dringendem bitte an.'
$hin.ForeColor = [Drawing.Color]::FromArgb(90, 90, 90)
$foto = Neu Windows.Forms.Button 24 252 250 34 'Bildschirmfoto aufnehmen …'
$foto.Visible = [bool]$d.bild
$sende = Neu Windows.Forms.Button 296 252 240 34 'Senden'
$mitBild = Neu Windows.Forms.Button 296 292 240 34 'Mit Bildschirmfoto senden'
$mitBild.Visible = $false
$abbr = Neu Windows.Forms.Button 24 292 150 34 'Abbrechen'
$vor = Neu Windows.Forms.PictureBox 24 340 512 288 ''
$vor.SizeMode = 'Zoom'; $vor.BorderStyle = 'FixedSingle'; $vor.Visible = $false
$vorHin = Neu Windows.Forms.Label 24 634 512 40 'So sieht die Technik das Bild. Es wird nur gesendet, wenn Sie „Mit Bildschirmfoto senden“ wählen; sonst wird es verworfen.'
$vorHin.Visible = $false
$f.Controls.AddRange(@($kopf, $fr, $tb, $hin, $foto, $sende, $mitBild, $abbr, $vor, $vorHin))

function Verkleinert($bmp) {
    $enc = [Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() | Where-Object { $_.MimeType -eq 'image/jpeg' }
    foreach ($breite in 1600, 1200, 800) {
        $w = [Math]::Min($breite, $bmp.Width); $h = [int]($bmp.Height * $w / $bmp.Width)
        $k = New-Object Drawing.Bitmap $w, $h
        $g = [Drawing.Graphics]::FromImage($k)
        $g.InterpolationMode = 'HighQualityBicubic'; $g.DrawImage($bmp, 0, 0, $w, $h); $g.Dispose()
        $p = New-Object Drawing.Imaging.EncoderParameters 1
        $p.Param[0] = New-Object Drawing.Imaging.EncoderParameter([Drawing.Imaging.Encoder]::Quality, [long]70)
        $ms = New-Object IO.MemoryStream
        $k.Save($ms, $enc, $p); $k.Dispose()
        if ($ms.Length -lt 1800000) { return $ms.ToArray() }
    }
    return $ms.ToArray()
}
$foto.Add_Click({
    $f.Hide(); [Windows.Forms.Application]::DoEvents(); Start-Sleep -Milliseconds 600
    $v = [Windows.Forms.SystemInformation]::VirtualScreen
    $bmp = New-Object Drawing.Bitmap $v.Width, $v.Height
    $g = [Drawing.Graphics]::FromImage($bmp); $g.CopyFromScreen($v.Left, $v.Top, 0, 0, $bmp.Size); $g.Dispose()
    $f.Show(); $f.Activate()
    $script:jpeg = Verkleinert $bmp
    $bmp.Dispose()
    $vor.Image = [Drawing.Image]::FromStream((New-Object IO.MemoryStream(, $script:jpeg)))
    $vor.Visible = $true; $vorHin.Visible = $true; $mitBild.Visible = $true
    $foto.Text = 'Neu aufnehmen …'
    $f.ClientSize = New-Object Drawing.Size(560, 690)
})
function Fertig($mit) {
    if ($tb.Text.Trim().Length -lt 5) {
        [void][Windows.Forms.MessageBox]::Show($f, 'Bitte beschreiben Sie das Problem kurz in einem Satz.', 'Technik kontaktieren')
        return
    }
    $bild = ''
    if ($mit -and $script:jpeg) { $bild = [Convert]::ToBase64String($script:jpeg) }
    $script:antwort = @{ text = $tb.Text.Trim(); bild = $bild; bestaetigt = [bool]$bild } | ConvertTo-Json -Compress
    $f.Close()
}
$sende.Add_Click({ Fertig $false })
$mitBild.Add_Click({ Fertig $true })
$abbr.Add_Click({ $f.Close() })
$f.CancelButton = $abbr
$f.Add_Shown({ $f.Activate(); $tb.Focus() })
[void]$f.ShowDialog()
if ($script:antwort) {
    [Console]::Out.Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($script:antwort)))
    exit 0
}
exit 3
