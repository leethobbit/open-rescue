# Builds release archives into dist/: a Windows zip (exe + START HERE.txt) and a Linux tarball.
# Run from the repo root on a clean, tagged commit:  pwsh scripts/release.ps1
# The version comes from internal/version; the commit is embedded by `go build` from git.
$ErrorActionPreference = 'Stop'
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'

$dirty = git status --porcelain
if ($dirty) { Write-Warning "Working tree has uncommitted changes; the build will report 'modified'." }

$version = (Select-String -Path internal/version/version.go -Pattern 'const Number = "([^"]+)"').Matches[0].Groups[1].Value
$dist = Join-Path (Get-Location) 'dist'
New-Item -ItemType Directory -Force $dist | Out-Null

function Build($goos, $goarch, $out) {
    $env:GOOS = $goos; $env:GOARCH = $goarch
    go build -trimpath -ldflags '-s -w' -o $out ./cmd/openrescue
    if ($LASTEXITCODE -ne 0) { throw "build failed for $goos/$goarch" }
}

# Windows
$stage = Join-Path $dist "openrescue-v$version-windows"
Remove-Item -Recurse -Force $stage -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $stage | Out-Null
Build 'windows' 'amd64' (Join-Path $stage 'openrescue.exe')
Copy-Item 'packaging/windows/START HERE.txt' $stage
Copy-Item 'packaging/windows/Try the demo.cmd' $stage
Copy-Item 'LICENSE' (Join-Path $stage 'LICENSE.txt')
$zip = Join-Path $dist "openrescue-v$version-windows-amd64.zip"
Remove-Item $zip -ErrorAction SilentlyContinue
Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip
Remove-Item -Recurse -Force $stage

# Linux (for servers without Docker)
$linux = Join-Path $dist "openrescue-v$version-linux-amd64"
Build 'linux' 'amd64' $linux

Remove-Item Env:GOOS, Env:GOARCH
Get-ChildItem $dist | ForEach-Object { '{0,10:N0} KB  {1}' -f ($_.Length / 1KB), $_.Name }
