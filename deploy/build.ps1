# Local Windows build helper.
#   .\deploy\build.ps1 -ServerUrl https://support.example.com
# Produces dist\RemoteAssist.exe (agent) and dist\remoteassist-linux-amd64 (server).
param(
    [Parameter(Mandatory = $true)][string]$ServerUrl,
    [string]$OutDir = "dist"
)
$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
New-Item -ItemType Directory -Force $OutDir | Out-Null
$env:CGO_ENABLED = '0'

$env:GOOS = 'windows'; $env:GOARCH = 'amd64'
go build -trimpath -ldflags "-s -w -H windowsgui -X main.serverURL=$ServerUrl" -o "$OutDir\RemoteAssist.exe" ./agent
if ($LASTEXITCODE -ne 0) { throw "agent build failed" }

$env:GOOS = 'linux'; $env:GOARCH = 'amd64'
go build -trimpath -ldflags "-s -w" -o "$OutDir\remoteassist-linux-amd64" ./server
if ($LASTEXITCODE -ne 0) { throw "server build failed" }

Remove-Item Env:GOOS, Env:GOARCH
Get-ChildItem $OutDir | Select-Object Name, Length
