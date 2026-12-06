# Uploads build\voice\ (inkshelfs-voice.exe, ptts_ffi.dll and its licences) to
# the GitHub release the app's manifest names, so Settings > Listening >
# Download can fetch it. Nothing is uploaded unless every file matches the
# SHA-256 pinned in internal\voicepack\voicehost-win-x64.json.
#
# The release is a pre-release with --latest=false: a download page linking to
# releases/latest/download/InkShelfs.exe must keep pointing at the app. Its tag
# points at the public repo's testing branch (or -Target), which has the voice
# program's source but none of the development repo's private files. Push that
# branch first.
#
#   .\scripts\build_voice.ps1 -Release voice-1   # build and pin
#   git commit internal\voicepack\voicehost-win-x64.json
#   .\scripts\publish_voice.ps1                  # upload (needs gh, logged in)
param(
    [string]$Manifest = "internal\voicepack\voicehost-win-x64.json",
    [string]$Target = ""
)
$ErrorActionPreference = "Continue"
Set-Location (Split-Path $PSScriptRoot) # the project folder
$m = Get-Content $Manifest -Raw | ConvertFrom-Json
$tag = $m.version
$repo = ($m.files[0].url -split "/")[3..4] -join "/"
$paths = @()
foreach ($f in $m.files) {
    $p = Join-Path "build\voice" $f.path
    if (-not (Test-Path $p)) { throw "$p is missing: run build_voice.ps1 first" }
    $sha = (Get-FileHash $p -Algorithm SHA256).Hash.ToLower()
    if ($sha -ne $f.sha256) { throw "$($f.path) doesn't match the manifest (rebuilt since pinning?). Run build_voice.ps1 -Release $tag again and commit the manifest." }
    $paths += $p
}
Write-Host "All $($paths.Count) files match the manifest for $tag." -ForegroundColor Green
gh release view $tag --repo $repo *> $null
if ($LASTEXITCODE -eq 0) {
    Write-Host "Release $tag exists: uploading (replacing files with the same names)..." -ForegroundColor Cyan
    gh release upload $tag @paths --repo $repo --clobber
} else {
    if (-not $Target) { $Target = "testing" }
    Write-Host "Creating pre-release $tag on $Target (not marked latest)..." -ForegroundColor Cyan
    gh release create $tag @paths --repo $repo --target $Target --prerelease --latest=false --title "InkShelfs voice program ($tag)" `
        --notes "The voice program InkShelfs downloads for listen mode (Settings > Listening). Not needed separately: the app fetches and verifies these files itself. Phonon runtime: xn-ptts (MIT OR Apache-2.0)."
}
if ($LASTEXITCODE -ne 0) { throw "gh failed" }
Write-Host "[OK] Published $tag to $repo" -ForegroundColor Green
