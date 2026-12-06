# Builds inkshelfs-voice.exe, the Phonon voice program for listen mode, into
# build\voice\ together with ptts_ffi.dll (Phonon's runtime, from xn-ptts).
#
# Needs: Go, MSYS2 MinGW gcc (as for the app), Rust with the GNU toolchain
# (rustup default stable-x86_64-pc-windows-gnu), git.
#
#   .\scripts\build_voice.ps1                  # pinned xn-ptts commit, x86-64-v3 CPUs
#   .\scripts\build_voice.ps1 -Cpu x86-64-v2   # older CPUs without AVX2
#   .\scripts\build_voice.ps1 -Release voice-2 # also pin these files in the app's download
#                                      # manifest for release tag voice-2; commit it,
#                                      # then run publish_voice.ps1
#
# Users don't get these files with InkShelfs.exe: the app downloads them from
# that GitHub release when they press Download in Settings > Listening, and
# checks each file against the SHA-256 pinned in the manifest.
param(
    [string]$XnPtts = "$env:LOCALAPPDATA\InkShelfs-build\xn-ptts",
    [string]$Commit = "45432e010d37f3d8aede95022718d7b0c3da4aca",
    [string]$Cpu = "x86-64-v3",
    [string]$Release = "",
    [string]$Repo = "sulaimankhan8/novelarchiver"
)
# Native tools (git, cargo) write progress to stderr, which Windows PowerShell
# would turn into terminating errors under "Stop"; exit codes are checked
# explicitly instead.
$ErrorActionPreference = "Continue"
$root = Split-Path $PSScriptRoot # the project folder (scripts\ is one level down)
$out = Join-Path $root "build\voice"
$env:PATH = "$env:USERPROFILE\.cargo\bin;C:\msys64\mingw64\bin;$env:PATH"

foreach ($tool in "git", "cargo", "go", "gcc") {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "$tool not found on PATH" }
}

# 1. xn-ptts source at the pinned commit.
if (-not (Test-Path "$XnPtts\.git")) {
    New-Item -ItemType Directory -Force (Split-Path $XnPtts) | Out-Null
    git clone --filter=blob:none https://github.com/gradium-ai/xn-ptts.git $XnPtts 2>&1 | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "git clone failed" }
}
Push-Location $XnPtts
try {
    $head = (git rev-parse HEAD).Trim()
    if ($head -ne $Commit) {
        git fetch --depth 1 origin $Commit 2>&1 | Out-Host
        git checkout --detach $Commit 2>&1 | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "could not check out xn-ptts $Commit" }
    }
    # 2. Phonon's C library, for a CPU baseline rather than this machine.
    $env:RUSTFLAGS = "-C target-cpu=$Cpu"
    Write-Host "[BUILD] ptts_ffi ($Cpu) ..." -ForegroundColor Cyan
    cargo build --release -p ptts-ffi 2>&1 | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "cargo build failed" }
}
finally {
    Remove-Item Env:RUSTFLAGS -ErrorAction SilentlyContinue
    Pop-Location
}

New-Item -ItemType Directory -Force $out | Out-Null
Copy-Item "$XnPtts\target\release\ptts_ffi.dll" $out -Force
Copy-Item "$XnPtts\target\release\libptts_ffi.dll.a" $out -Force
Copy-Item "$XnPtts\ptts-ffi\include\ptts.h" $out -Force
Copy-Item "$XnPtts\LICENSE-MIT" "$out\ptts-LICENSE-MIT.txt" -Force
Copy-Item "$XnPtts\LICENSE-APACHE" "$out\ptts-LICENSE-APACHE.txt" -Force

# 3. The Go voice host, linked against it.
Write-Host "[BUILD] inkshelfs-voice.exe ..." -ForegroundColor Cyan
$env:CGO_ENABLED = "1"
Push-Location $root
go build -tags "voicehost ptts" -trimpath -ldflags "-s -w" -o "$out\inkshelfs-voice.exe" ./cmd/voicehost 2>&1 | Out-Host
Pop-Location
if ($LASTEXITCODE -ne 0) { throw "go build failed" }

& (Join-Path $PSScriptRoot "check_no_gpl.ps1") "$out\inkshelfs-voice.exe" "$out\ptts_ffi.dll"
if ($LASTEXITCODE -ne 0) { throw "GPL check failed" }
Get-ChildItem $out -File | ForEach-Object { "{0,-28} {1,8:N1} MB" -f $_.Name, ($_.Length / 1MB) }
Write-Host "[OK] $out" -ForegroundColor Green

# 4. Optionally pin these exact files in the app's download manifest.
if ($Release) {
    $files = foreach ($n in "inkshelfs-voice.exe", "ptts_ffi.dll", "ptts-LICENSE-MIT.txt", "ptts-LICENSE-APACHE.txt") {
        $f = Get-Item (Join-Path $out $n)
        [ordered]@{ path = $n; url = "https://github.com/$Repo/releases/download/$Release/$n"; size = $f.Length
            sha256 = (Get-FileHash $f.FullName -Algorithm SHA256).Hash.ToLower() }
    }
    $m = [ordered]@{ id = "voicehost-win-x64"; name = "InkShelfs voice program (Windows x64)"; version = $Release
        license = "MIT OR Apache-2.0 (xn-ptts); InkShelfs"
        source = "github.com/$Repo release $Release, built by build_voice.ps1 from xn-ptts $($Commit.Substring(0, 7))"
        files = @($files) }
    $manifest = Join-Path $root "internal\voicepack\voicehost-win-x64.json"
    [System.IO.File]::WriteAllText($manifest, ($m | ConvertTo-Json -Depth 4) + "`n", (New-Object System.Text.UTF8Encoding $false))
    Write-Host "[OK] Manifest pinned to $Release. Commit it, then run .\scripts\publish_voice.ps1" -ForegroundColor Green
}
