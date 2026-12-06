# Builds the Android app into dist\latest\. Works from any folder.
#   .\scripts\build_apk.ps1                 debug APK (phones + emulators)          -> InkShelfs.apk
#   .\scripts\build_apk.ps1 -Release        signed, shrunk APK for phones           -> InkShelfs-release.apk
#   .\scripts\build_apk.ps1 -Release -DebugSign   same, signed with the debug key (test builds)
#   .\scripts\build_apk.ps1 -ReleaseTest    the shrunk release, debug-signed, installing as a separate
#                                   app (com.novelarchiver.app.rtest) beside the real one
#   add -Inspectable to allow chrome://inspect on the WebViews (developer testing only)
#   add -NoVoice to leave out listen mode's Phonon voice engine (no Rust needed)
#   add -Strip to a debug build to share it (the user's own phone): debug details
#                                   that name this computer's folders are left out, and checked
# Release signing reads android\keystore.properties; see README "Android release".
# Listen mode needs Rust (rustup target add aarch64-linux-android) to build
# Phonon's runtime from xn-ptts; it runs inside the Go core on 64-bit ARM.
param(
    [switch]$Release,
    [switch]$ReleaseTest,
    [switch]$DebugSign,
    [switch]$Inspectable,
    [switch]$NoVoice,
    [switch]$Strip,
    [string]$XnPtts = "$env:LOCALAPPDATA\InkShelfs-build\xn-ptts",
    [string]$XnPttsCommit = "45432e010d37f3d8aede95022718d7b0c3da4aca"
)
# The project folder (scripts\ is one level down); paths below are relative to it.
$root = Split-Path $PSScriptRoot
Set-Location $root

Write-Host "=======================================================" -ForegroundColor Cyan
Write-Host "         InkShelfs - Android APK Build" -ForegroundColor Cyan
Write-Host "=======================================================" -ForegroundColor Cyan
Write-Host ""

# Tool locations (override with your own env vars if different)
if (-not $env:JAVA_HOME) { $env:JAVA_HOME = "C:\Program Files\Eclipse Adoptium\jdk-17.0.6.10-hotspot" }
if (-not $env:ANDROID_HOME) { $env:ANDROID_HOME = "$env:LOCALAPPDATA\Android\Sdk" }
if (-not $env:ANDROID_NDK_HOME) {
    $ndk = Get-ChildItem "$env:ANDROID_HOME\ndk" -Directory -ErrorAction SilentlyContinue | Sort-Object Name -Descending | Select-Object -First 1
    if (-not $ndk) {
        Write-Host "[ERROR] No Android NDK found. Install one: sdkmanager ndk/29.0.14206865" -ForegroundColor Red
        exit 1
    }
    $env:ANDROID_NDK_HOME = $ndk.FullName
}
$gomobile = "$HOME\go\bin\gomobile.exe"
if (-not (Test-Path $gomobile)) {
    Write-Host "[SETUP] Installing gomobile..." -ForegroundColor Yellow
    go install golang.org/x/mobile/cmd/gomobile@latest
    go install golang.org/x/mobile/cmd/gobind@latest
}
$env:PATH = "$HOME\go\bin;$env:PATH"
# Low-memory machines: compile two packages at a time.
if (-not $env:GOFLAGS) { $env:GOFLAGS = "-p=2" }

if ($Release -and -not $DebugSign -and -not (Test-Path "android\keystore.properties")) {
    Write-Host "[ERROR] Release builds need your signing key: create android\keystore.properties (see README, 'Android release')." -ForegroundColor Red
    Write-Host "        For a local test without a key, add -DebugSign." -ForegroundColor Yellow
    exit 1
}

# 0. Listen mode: Phonon's runtime for 64-bit ARM -> jniLibs, linked by the Go core.
$jni = "android\app\src\main\jniLibs\arm64-v8a"
$goTags = ""
if (-not $NoVoice) {
    $cargo = "$env:USERPROFILE\.cargo\bin\cargo.exe"
    if (-not (Test-Path $cargo)) {
        Write-Host "[ERROR] Listen mode needs Rust (rustup.rs, GNU toolchain) and: rustup target add aarch64-linux-android. Or build with -NoVoice." -ForegroundColor Red
        exit 1
    }
    if (-not (Test-Path "$XnPtts\.git")) {
        New-Item -ItemType Directory -Force (Split-Path $XnPtts) | Out-Null
        git clone --filter=blob:none https://github.com/gradium-ai/xn-ptts.git $XnPtts 2>&1 | Out-Host
    }
    Push-Location $XnPtts
    if ((git rev-parse HEAD).Trim() -ne $XnPttsCommit) {
        git fetch --depth 1 origin $XnPttsCommit 2>&1 | Out-Host
        git checkout --detach $XnPttsCommit 2>&1 | Out-Host
    }
    $ndkBin = "$env:ANDROID_NDK_HOME\toolchains\llvm\prebuilt\windows-x86_64\bin"
    $env:PATH = "$env:USERPROFILE\.cargo\bin;$ndkBin;$env:PATH"
    $env:CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER = "$ndkBin\aarch64-linux-android24-clang.cmd"
    $env:CC_aarch64_linux_android = "$ndkBin\aarch64-linux-android24-clang.cmd"
    $env:CXX_aarch64_linux_android = "$ndkBin\aarch64-linux-android24-clang++.cmd"
    $env:AR_aarch64_linux_android = "$ndkBin\llvm-ar.exe"
    # 16 KB pages (Android 15+), and the ARMv8.2 features 64-bit phones of
    # the last several years have (as xn-ptts' own android/build.sh).
    $env:CARGO_TARGET_AARCH64_LINUX_ANDROID_RUSTFLAGS = "-C strip=symbols -C link-arg=-Wl,-z,max-page-size=16384 -C target-cpu=generic -C target-feature=+dotprod,+fp16"
    # Leave this computer's folders (and user name) out of the library. The
    # flags are split at spaces, so a folder with one in it can't be listed;
    # check_no_paths.ps1 then stops a release.
    $cargoHome = if ($env:CARGO_HOME) { $env:CARGO_HOME } else { "$env:USERPROFILE\.cargo" }
    foreach ($map in @(@($cargoHome, "cargo"), @($XnPtts, "xn-ptts"))) {
        if ($map[0] -notmatch '\s') { $env:CARGO_TARGET_AARCH64_LINUX_ANDROID_RUSTFLAGS += " --remap-path-prefix=$($map[0])=$($map[1])" }
    }
    Write-Host "[BUILD] Phonon runtime for arm64-v8a (cargo)..." -ForegroundColor Cyan
    & $cargo build --release -p ptts-ffi --target aarch64-linux-android 2>&1 | Where-Object { "$_" -notmatch "^\s+Compiling" } | Out-Host
    $ok = $LASTEXITCODE -eq 0
    Pop-Location
    if (-not $ok) { Write-Host "[ERROR] Building Phonon's runtime failed (or use -NoVoice)." -ForegroundColor Red; exit 1 }
    $so = "$XnPtts\target\aarch64-linux-android\release\libptts_ffi.so"
    & "$PSScriptRoot\check_no_gpl.ps1" $so
    if ($LASTEXITCODE -ne 0) { exit 1 }
    New-Item -ItemType Directory -Force "build\android\arm64-v8a", $jni | Out-Null
    Copy-Item $so "build\android\arm64-v8a\" -Force
    Copy-Item $so "$jni\" -Force
    $goTags = "ptts"
    # The Go core links against it; keep its pages 16 KB aligned too.
    $env:CGO_LDFLAGS = "-Wl,-z,max-page-size=16384"
} elseif (Test-Path "$jni\libptts_ffi.so") {
    Remove-Item "$jni\libptts_ffi.so"
}

if ($ReleaseTest) { $Release = $true; $DebugSign = $true }

# 1. Go core -> android/app/libs/core.aar (same engine as the desktop app)
if ($Release) {
    # Real phones only (64- and 32-bit ARM); debug info stripped.
    $targets = "android/arm64,android/arm"
    $ldflags = "-s -w"
} else {
    # Phones + x86_64 emulators.
    $targets = "android/arm64,android/amd64"
    $ldflags = if ($Strip) { "-s -w" } else { "" }
}
Write-Host "[BUILD] Go core for $targets (gomobile bind)..." -ForegroundColor Cyan
New-Item -ItemType Directory -Force "android\app\libs" | Out-Null
# Even with -trimpath, Go's build details name the folder gomobile links the
# project from. Bind from a temporary drive letter for the parent folder, so
# that is "Z:\scrapoing" and not a folder with the user's name.
$drive = [char[]]"ZYXWVUTSRQPONML" | ForEach-Object { "${_}:" } | Where-Object { -not (Test-Path "$_\") } | Select-Object -First 1
$here = $root
if ($drive) {
    subst $drive (Split-Path $root)
    $mapped = "$drive\$(Split-Path $root -Leaf)"
    if ($LASTEXITCODE -eq 0 -and (Test-Path "$mapped\go.mod")) { $here = $mapped }
}
try {
    Push-Location $here
    & $gomobile bind -trimpath -target="$targets" -androidapi 24 -tags="$goTags" -ldflags="$ldflags" -javapkg com.novelarchiver.core -o android\app\libs\core.aar ./mobile
    $bound = $LASTEXITCODE
} finally {
    Pop-Location
    if ($here -ne $root) { subst $drive /D }
}
if ($bound -ne 0) {
    Write-Host "[ERROR] gomobile bind failed!" -ForegroundColor Red
    exit 1
}

# 2. APK
$gradleBat = Get-ChildItem "$HOME\.gradle\wrapper\dists" -Recurse -Filter gradle.bat -ErrorAction SilentlyContinue | Sort-Object FullName -Descending | Select-Object -First 1 -ExpandProperty FullName
if (-not $gradleBat) {
    Write-Host "[ERROR] Gradle not found under ~/.gradle/wrapper/dists" -ForegroundColor Red
    exit 1
}
if ($Release) {
    $task = "assembleRelease"
    $extra = @()
    if ($DebugSign) { $extra += "-PdebugSign" }
    if ($Inspectable) { $extra += "-Pinspectable" }
    if ($ReleaseTest) { $extra += "-PreleaseTest" }
    $apk = "android\app\build\outputs\apk\release\app-release.apk"
    $out = if ($ReleaseTest) { "dist\latest\InkShelfs-releasetest.apk" } else { "dist\latest\InkShelfs-release.apk" }
} else {
    $task = "assembleDebug"
    $extra = @()
    $apk = "android\app\build\outputs\apk\debug\app-debug.apk"
    $out = "dist\latest\InkShelfs.apk"
}
Write-Host "[BUILD] Android APK ($task)..." -ForegroundColor Cyan
& $gradleBat -p android $task @extra

if ($LASTEXITCODE -eq 0 -and (Test-Path $apk)) {
    if ($Release -or $Strip) {
        & "$PSScriptRoot\check_no_paths.ps1" $apk
        if ($LASTEXITCODE -ne 0) { exit 1 }
    }
    New-Item -ItemType Directory -Force (Split-Path $out) | Out-Null
    Copy-Item $apk $out -Force
    # Android 15+ needs 64-bit native libraries aligned to 16 KB pages.
    $readelf = Get-ChildItem "$env:ANDROID_NDK_HOME\toolchains\llvm\prebuilt" -Recurse -Filter llvm-readelf.exe -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty FullName
    if ($readelf) {
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $tmpLib = Join-Path $env:TEMP "inkshelfs-apk-libs"
        Remove-Item -Recurse -Force $tmpLib -ErrorAction SilentlyContinue
        New-Item -ItemType Directory $tmpLib | Out-Null
        $zip = [IO.Compression.ZipFile]::OpenRead((Resolve-Path $out))
        $bad = @()
        foreach ($e in $zip.Entries | Where-Object { $_.FullName -match '^lib/(arm64-v8a|x86_64)/.+\.so$' }) {
            $f = Join-Path $tmpLib ($e.FullName -replace '/', '_')
            [IO.Compression.ZipFileExtensions]::ExtractToFile($e, $f, $true)
            $aligns = & $readelf -lW $f | Select-String '^\s+LOAD' | ForEach-Object { [Convert]::ToInt64((($_.Line.Trim() -split '\s+')[-1]), 16) }
            if (($aligns | Measure-Object -Minimum).Minimum -lt 0x4000) { $bad += $e.FullName }
        }
        $zip.Dispose()
        Remove-Item -Recurse -Force $tmpLib -ErrorAction SilentlyContinue
        if ($bad) {
            Write-Host "[ERROR] Not 16 KB aligned (Android 15+ won't load them): $($bad -join ', ')" -ForegroundColor Red
            exit 1
        }
        Write-Host "[OK] 64-bit native libraries are 16 KB aligned" -ForegroundColor Green
    }
    $sizeMb = [math]::Round((Get-Item $out).Length / 1MB, 2)
    Write-Host ""
    Write-Host "[SUCCESS] $out ($sizeMb MB)" -ForegroundColor Green
    if ($Release -and $DebugSign) {
        Write-Host "          Signed with the DEBUG key: fine for testing, not for sharing." -ForegroundColor Yellow
    }
} else {
    Write-Host "[ERROR] Android APK build failed!" -ForegroundColor Red
    exit 1
}
