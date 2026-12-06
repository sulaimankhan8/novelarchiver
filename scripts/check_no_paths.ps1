# Fails if a built file contains this computer's user folder (which has the
# Windows user name in it). Compilers record the paths of the files they
# build; build.ps1 and build_apk.ps1 turn that off and run this on what they
# make. Looks inside .apk files too.
#
#   .\scripts\check_no_paths.ps1 dist\latest\InkShelfs.exe dist\latest\InkShelfs-release.apk
param([Parameter(Mandatory = $true, ValueFromRemainingArguments = $true)][string[]]$Files)
Add-Type -AssemblyName System.IO.Compression.FileSystem

# C:\Users\Name with either kind of slash, single or doubled, with or without
# the drive (/c/Users/Name), as text or as UTF-16.
$folder = ($env:USERPROFILE -replace '^[A-Za-z]:', '').Trim('\')
$parts = $folder -split '\\' | ForEach-Object { [regex]::Escape($_) }
$asText = New-Object regex (($parts -join '[\\/]{1,2}'), 'IgnoreCase')
$asUtf16 = New-Object regex ([regex]::Escape((($folder.ToCharArray()) -join "`0")), 'IgnoreCase')
$latin1 = [Text.Encoding]::GetEncoding(28591) # one character per byte

function Measure-UserPath([byte[]]$Bytes) {
    $text = $latin1.GetString($Bytes)
    return $asText.Matches($text).Count + $asUtf16.Matches($text).Count
}

$bad = @()
foreach ($f in $Files) {
    if (-not (Test-Path $f)) { throw "check_no_paths: $f not found" }
    $full = (Resolve-Path $f).Path
    if ($full -match '\.(apk|aar|zip)$') {
        $zip = [IO.Compression.ZipFile]::OpenRead($full)
        try {
            foreach ($e in $zip.Entries | Where-Object { $_.Length -gt 0 }) {
                $ms = New-Object IO.MemoryStream
                $in = $e.Open()
                $in.CopyTo($ms)
                $in.Dispose()
                $n = Measure-UserPath $ms.ToArray()
                $ms.Dispose()
                if ($n) { $bad += "$f > $($e.FullName) ($n)" }
            }
        } finally { $zip.Dispose() }
    } else {
        $n = Measure-UserPath ([IO.File]::ReadAllBytes($full))
        if ($n) { $bad += "$f ($n)" }
    }
}
if ($bad) {
    Write-Host "[ERROR] This computer's user folder is in: $($bad -join '; ')" -ForegroundColor Red
    exit 1
}
Write-Host "[OK] No user folder paths in $($Files.Count) file(s)" -ForegroundColor Green
