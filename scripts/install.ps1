# install.ps1 - download the latest freelane release for
# this machine, verify it, set up .env, and print the next steps.
#
# Default per-user layout (no admin rights required):
#   binary + template:  %LOCALAPPDATA%\Programs\freelane\freelane.exe
#   live .env:          %APPDATA%\freelane\.env (created from .env.example;
#                       the runtime resolves it there when no ./.env is in the
#                       working directory)
# Pass -Dir <path> to install elsewhere and keep the legacy layout: the binary
# and the .env both live in <path>, config resolved from the working directory.
# Make sure the .gitignore entry for .env covers the data dirs too when you
# override -Dir into a repository checkout.
#
# Zero-knowledge user flow:
#   1. Open PowerShell (Windows Terminal / pwsh or powershell.exe)
#   2. Run:
#        irm https://raw.githubusercontent.com/trefeon/freelane-proxy/main/scripts/install.ps1 | iex
#   3. Read what it prints. It downloads the binary, creates .env from the
#      example, and prints the next steps.
#
# What it does NOT do: modify system paths or install services.

param(
  [string]$Dir = "",          # install directory; default: %LOCALAPPDATA%\Programs\freelane (pass -Dir for the legacy cwd-based layout)
  [switch]$NoEnv,             # do not create .env (advanced)
  [switch]$Force,             # re-download even if the binary already exists (default layout: never overwrites an existing live .env)
  [string]$EnvFile = ""       # explicit .env target (advanced)
)
$ErrorActionPreference = "Stop"
$Repo = "trefeon/freelane-proxy"
# Per-user paths; fall back to home-based paths when the env vars are unset
# (the same fallback the runtime uses in backend/internal/config).
$localAppData = $env:LOCALAPPDATA
if (-not $localAppData) { $localAppData = Join-Path $env:USERPROFILE "AppData\Local" }
$appData = $env:APPDATA
if (-not $appData) { $appData = Join-Path $env:USERPROFILE "AppData\Roaming" }

Write-Host ""
Write-Host "Installing freelane (latest release)..." -ForegroundColor Cyan
Write-Host ""

# --- 1. target directory -----------------------------------------------------
# Default: the per-user program directory (%LOCALAPPDATA%\Programs\freelane)
# so no admin rights are needed. An explicit -Dir keeps the legacy layout: the
# binary and the .env both live in $Dir (dev checkouts, custom locations).
$UseLegacyLayout = [bool]$Dir
if (-not $Dir) { $Dir = Join-Path $localAppData "Programs\freelane" }
New-Item -ItemType Directory -Force -Path $Dir | Out-Null

# Live config path. Default layout: %APPDATA%\freelane\.env (the runtime's
# Windows config dir). Legacy (-Dir) and -EnvFile keep the historic behavior.
$envPath = $EnvFile
if (-not $envPath) {
  if ($UseLegacyLayout) { $envPath = Join-Path $Dir ".env" } else { $envPath = Join-Path $appData "freelane\.env" }
}

# --- 2. proxy installer dependencies ----------------------------------------
Write-Host "Step 1/2: install the proxy" -ForegroundColor Cyan
# --- 3. resolve the latest release ------------------------------------------
$release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "freelane-installer" }
$version = $release.tag_name -replace '^v', ''  # assets use 0.1.1, tag is v0.1.1
Write-Host "Latest release: v$version" -ForegroundColor Green

$arch = $env:PROCESSOR_ARCHITECTURE
if ($arch -match "ARM64") { $goarch = "arm64" } elseif ($arch -match "AMD64|x86_64") { $goarch = "amd64" } else { $goarch = "amd64" }
$want = "freelane_${version}_windows_${goarch}.zip"
Write-Host "Asset: $want" -ForegroundColor Green

# --- 4. already installed? ---------------------------------------------------
$exe = Join-Path $Dir "freelane.exe"
if (Test-Path -LiteralPath $exe) {
  if (-not $Force) {
    Write-Host "freelane already exists: $exe" -ForegroundColor Yellow
    Write-Host "Skipping the download (re-run with -Force to update)." -ForegroundColor Yellow
  } else {
    Write-Host "Re-downloading (forced)..." -ForegroundColor Cyan
  }
}
if (-not (Test-Path -LiteralPath $exe) -or $Force) {
  $asset = $release.assets | Where-Object { $_.name -eq $want } | Select-Object -First 1
  $checksumAsset = $release.assets | Where-Object { $_.name -eq "checksums.txt" } | Select-Object -First 1
  if (-not $asset) { Write-Host "ERROR: asset $want not found in the release." -ForegroundColor Red; exit 1 }
  if (-not $checksumAsset) { Write-Host "ERROR: release has no checksums.txt - refusing to install" -ForegroundColor Red; exit 1 }

  # --- 5. download + verify ----------------------------------------------------
  $tmp = Join-Path $env:TEMP "freelane-install"
  New-Item -ItemType Directory -Force -Path $tmp | Out-Null
  $zip = Join-Path $tmp $want
  $sums = Join-Path $tmp "checksums.txt"

  Write-Host "Downloading..." -ForegroundColor Cyan
  Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $zip
  Invoke-WebRequest -Uri $checksumAsset.browser_download_url -OutFile $sums

  # Get-FileHash is PS6+; compute SHA256 via .NET so Windows PowerShell 5.1 works too.
  $sha = [System.Security.Cryptography.SHA256]::Create()
  try {
    $stream = [System.IO.File]::OpenRead($zip)
    try {
      $hash = ([System.BitConverter]::ToString($sha.ComputeHash($stream))).Replace("-", "").ToLower()
    } finally {
      $stream.Dispose()
    }
  } finally {
    $sha.Dispose()
  }
  $expected = (Get-Content -LiteralPath $sums | Where-Object { $_ -like "*$want*" } | Select-Object -First 1).Split(" ")[0]
  if ($hash -ne $expected) {
    Write-Host "ERROR: checksum mismatch for $want" -ForegroundColor Red
    Write-Host "  expected: $expected" -ForegroundColor Red
    Write-Host "  actual:   $hash" -ForegroundColor Red
    exit 1
  }
  Write-Host "Checksum OK." -ForegroundColor Green

  # --- 6. extract --------------------------------------------------------------
  Expand-Archive -LiteralPath $zip -DestinationPath $Dir -Force
  if (-not (Test-Path -LiteralPath $exe)) {
    Write-Host "WARNING: freelane.exe not found at $exe after extraction." -ForegroundColor Yellow
    Get-ChildItem -LiteralPath $Dir -Recurse -Filter "freelane.exe" | ForEach-Object { Write-Host "  found: $($_.FullName)" -ForegroundColor Yellow }
  }
}

# --- 7. .env - created from the shipped example in the config dir ------------
# Default layout: the live .env goes to %APPDATA%\freelane\.env (the
# runtime's Windows config dir) while .env.example stays in the install root as
# a template. -Force re-runs the download but never overwrites an existing live
# .env. Legacy (-Dir) mode keeps the historic behavior (recreate with -Force).
Write-Host "Step 2/2: configuration (.env)" -ForegroundColor Cyan
if (-not $NoEnv) {
  $recreateEnv = $UseLegacyLayout -and $Force
  if (-not (Test-Path -LiteralPath $envPath) -or $recreateEnv) {
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $envPath) | Out-Null
    $example = Join-Path $Dir ".env.example"
    if (Test-Path -LiteralPath $example) {
      Copy-Item -LiteralPath $example -Destination $envPath -Force
      Write-Host ".env created from .env.example: $envPath" -ForegroundColor Green
    } else {
      $exampleUrl = "https://raw.githubusercontent.com/$Repo/main/.env.example"
      try {
        Invoke-WebRequest -Uri $exampleUrl -OutFile $envPath
        Write-Host ".env downloaded from the documented .env.example" -ForegroundColor Green
      } catch {
        [System.IO.File]::WriteAllText($envPath, "LISTEN_ADDR=127.0.0.1:3457`nADMIN_TOKEN=123456`nAPI_KEYS=`n", (New-Object System.Text.UTF8Encoding($false)))
        Write-Host ".env created (minimal fallback)" -ForegroundColor Yellow
      }
    }
  } else {
    if ($UseLegacyLayout) {
      Write-Host ".env already exists; keeping it (re-run with -Force to recreate)." -ForegroundColor Green
    } else {
      Write-Host ".env already exists; keeping it: $envPath" -ForegroundColor Green
      Write-Host "(-Force updates the binary and keeps the live config.)" -ForegroundColor Yellow
    }
  }
}

# --- 8. next steps & doctor check -------------------------------------------
Write-Host ""
Write-Host "Installation complete! Config: $envPath" -ForegroundColor Green
Write-Host ""

if (Test-Path -LiteralPath $exe) {
  Write-Host "Running self-diagnostic doctor..." -ForegroundColor Cyan
  & $exe -doctor
  Write-Host ""
}

Write-Host "Next steps:" -ForegroundColor Cyan
Write-Host "  Open the dashboard first: http://localhost:3457/admin - finish the configuration there"
Write-Host "  1. 1-Click Client Setup:   cd `"$Dir`"; .\freelane-ops.exe -setup"
Write-Host "  2. Start the proxy server: cd `"$Dir`"; .\freelane.exe"
Write-Host ""
Write-Host "Test the proxy:" -ForegroundColor Cyan
Write-Host "  curl http://localhost:3457/healthz"
Write-Host "  curl http://localhost:3457/v1/models"
Write-Host "  curl -s -X POST http://localhost:3457/v1/chat/completions -H 'Content-Type: application/json' -d '{\`"model\`":\`"deepseek/deepseek-v4-flash\`",\`"messages\`":[{\`"role\`":\`"user\`",\`"content\`":\`"Say hello\`"}],\`"stream\`":false}'"
Write-Host ""
Write-Host "Quick Integration: Point your AI tools (Continue, Cursor, OpenCode, Aider, 9router) to http://localhost:3457/v1" -ForegroundColor Green
