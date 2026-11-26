param(
    [ValidateSet('linux', 'windows', 'darwin')]
    [string]$TargetOS = 'linux',
    [ValidateSet('amd64', 'arm64')]
    [string]$TargetArch = 'amd64'
)

$ErrorActionPreference = 'Stop'
$repositoryRoot = Split-Path -Parent $PSScriptRoot
$previousOS = $env:GOOS
$previousArch = $env:GOARCH
$previousCGO = $env:CGO_ENABLED
Push-Location -LiteralPath $repositoryRoot
try {
    $env:GOOS = $TargetOS
    $env:GOARCH = $TargetArch
    $env:CGO_ENABLED = '0'
    $binaryName = if ($TargetOS -eq 'windows') { 'gofilegrab.exe' } else { 'gofilegrab' }
    $null = New-Item -ItemType Directory -Path bin -Force
    $outputPath = Join-Path 'bin' $binaryName
    & go build -trimpath -buildvcs=false -ldflags '-s -w' -o $outputPath .
    if ($LASTEXITCODE -ne 0) { throw 'GoFileGrab build failed.' }
    Write-Output "Built $outputPath ($TargetOS/$TargetArch)"
} finally {
    $env:GOOS = $previousOS
    $env:GOARCH = $previousArch
    $env:CGO_ENABLED = $previousCGO
    Pop-Location
}
