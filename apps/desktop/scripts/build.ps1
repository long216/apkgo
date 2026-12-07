param([switch]$Installer)
$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
$env:GOWORK = 'off'
node scripts/check-local.mjs
if ($LASTEXITCODE -ne 0) { throw '本地核心检查失败' }
$buildArgs = @('build', '-platform', 'windows/amd64')
if ($Installer) { $buildArgs += '-nsis' }
go run github.com/wailsapp/wails/v2/cmd/wails @buildArgs
if ($LASTEXITCODE -ne 0) { throw 'Windows 构建失败' }
