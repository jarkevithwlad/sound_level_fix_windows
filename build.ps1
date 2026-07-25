[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$projectRoot = $PSScriptRoot
$outputDirectory = Join-Path $projectRoot 'bin'
$buildCacheDirectory = Join-Path $projectRoot '.gocache'
$goConfigDirectory = Join-Path $projectRoot '.go-config'

New-Item -ItemType Directory -Force -Path $outputDirectory | Out-Null
New-Item -ItemType Directory -Force -Path $buildCacheDirectory | Out-Null
New-Item -ItemType Directory -Force -Path $goConfigDirectory | Out-Null

$previousTelemetry = $env:GOTELEMETRY
$previousGoCache = $env:GOCACHE
$previousAppData = $env:APPDATA
$env:GOTELEMETRY = 'off'
$env:GOCACHE = $buildCacheDirectory
$env:APPDATA = $goConfigDirectory

try {
    Push-Location $projectRoot
    try {
        go test ./...
        if ($LASTEXITCODE -ne 0) {
            throw "Go tests failed with exit code $LASTEXITCODE."
        }

        go build -buildvcs=false -trimpath -o (Join-Path $outputDirectory 'sound-level-fix-debug.exe') .
        if ($LASTEXITCODE -ne 0) {
            throw "Debug build failed with exit code $LASTEXITCODE."
        }

        go build -buildvcs=false -trimpath -ldflags '-s -w -H windowsgui -X main.buildMode=release' -o (Join-Path $outputDirectory 'sound-level-fix.exe') .
        if ($LASTEXITCODE -ne 0) {
            throw "Release build failed with exit code $LASTEXITCODE."
        }
    }
    finally {
        Pop-Location
    }
}
finally {
    $env:GOTELEMETRY = $previousTelemetry
    $env:GOCACHE = $previousGoCache
    $env:APPDATA = $previousAppData
}

Write-Host ''
Write-Host 'Build completed:'
Write-Host "  Debug:   $(Join-Path $outputDirectory 'sound-level-fix-debug.exe')"
Write-Host "  Release: $(Join-Path $outputDirectory 'sound-level-fix.exe')"
