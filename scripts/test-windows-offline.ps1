# Run from any directory after building the embedded panel. Does not
# install dependencies, change the machine port range or run the WAN soak.
[CmdletBinding()]
param(
    [ValidateRange(1, 1800)][int]$MaxWaitSeconds = 300,
    [switch]$CheckOnly
)
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'This local test entry point requires Windows.' }

function Get-MarmotLoopbackWaitCount {
    $tcp = netstat.exe -an -p tcp
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the TCP socket table.' }
    return ($tcp | Select-String '127[.]0[.]0[.]1.*TIME_WAIT' | Measure-Object).Count
}

# One suite exercises 10,000 simultaneously open local connections.
# Avoid combining a new wave with the tail of the previous run.
$timer = [Diagnostics.Stopwatch]::StartNew()
while (($pending = Get-MarmotLoopbackWaitCount) -ge 1000) {
    if ($CheckOnly) { break }
    if ($timer.Elapsed.TotalSeconds -ge $MaxWaitSeconds) {
        throw "Still waiting for $pending loopback sockets to leave TIME_WAIT. No tests started."
    }
    Write-Verbose "Waiting for $pending loopback sockets"
    Start-Sleep -Seconds 5
}
Write-Output "Loopback sockets in TIME_WAIT = $pending"
if ($CheckOnly) { return }

$previousProxy = $env:GOPROXY
$previousToolchain = $env:GOTOOLCHAIN
Push-Location -LiteralPath (Join-Path $PSScriptRoot '../backend')
try {
    $env:GOPROXY = 'off'
    $env:GOTOOLCHAIN = 'local'
    go test -p 2 -count=1 -skip 'Soak|TestR14' ./...
    if ($LASTEXITCODE -ne 0) { throw 'Local Go tests failed.' }
} finally {
    $env:GOPROXY = $previousProxy
    $env:GOTOOLCHAIN = $previousToolchain
    Pop-Location
}
