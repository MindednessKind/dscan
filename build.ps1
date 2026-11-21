# Build fully static dscan binaries for all common platforms.
$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

$env:CGO_ENABLED = "0"
New-Item -ItemType Directory -Force -Path dist | Out-Null

$targets = @(
    @{ OS = "windows"; Arch = "amd64"; Out = "dscan_windows_amd64.exe" },
    @{ OS = "windows"; Arch = "arm64"; Out = "dscan_windows_arm64.exe" },
    @{ OS = "linux";   Arch = "amd64"; Out = "dscan_linux_amd64" },
    @{ OS = "linux";   Arch = "arm64"; Out = "dscan_linux_arm64" },
    @{ OS = "darwin";  Arch = "amd64"; Out = "dscan_darwin_amd64" },
    @{ OS = "darwin";  Arch = "arm64"; Out = "dscan_darwin_arm64" }
)

foreach ($t in $targets) {
    Write-Host "building $($t.OS)/$($t.Arch) -> dist/$($t.Out)"
    $env:GOOS = $t.OS
    $env:GOARCH = $t.Arch
    go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "dist/$($t.Out)" .
    if ($LASTEXITCODE -ne 0) { throw "build failed: $($t.Out)" }
}

Get-ChildItem dist | Select-Object Name, Length
