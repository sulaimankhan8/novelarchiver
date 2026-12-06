# Fails if a voice binary contains espeak-ng or piper-phonemize (GPL-3.0).
# InkShelfs phonemizes in Go and Phonon's runtime (xn-ptts) doesn't use
# espeak, so neither may ever be linked in: shipping them would put the app
# under the GPL. Run by build_voice.ps1 and build_apk.ps1 on what they build.
#
#   .\scripts\check_no_gpl.ps1 build\voice\inkshelfs-voice.exe build\voice\ptts_ffi.dll
param([Parameter(Mandatory = $true, ValueFromRemainingArguments = $true)][string[]]$Files)
$bad = @()
foreach ($f in $Files) {
    if (-not (Test-Path $f)) { throw "check_no_gpl: $f not found" }
    $text = [Text.Encoding]::ASCII.GetString([IO.File]::ReadAllBytes((Resolve-Path $f)))
    $hits = [regex]::Matches($text, '(?i)espeak|piper_phonemize') | ForEach-Object Value | Select-Object -Unique
    if ($hits) { $bad += "$f ($($hits -join ', '))" }
}
if ($bad) {
    Write-Host "[ERROR] GPL speech code found in: $($bad -join '; ')" -ForegroundColor Red
    exit 1
}
Write-Host "[OK] No espeak / piper-phonemize in $($Files.Count) file(s)" -ForegroundColor Green
