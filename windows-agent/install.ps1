$ErrorActionPreference = 'Stop'
try {
    $source = Join-Path $PSScriptRoot 'LanPCMonitor.exe'
    if (-not (Test-Path -LiteralPath $source -PathType Leaf)) {
        throw 'Please extract the complete agent ZIP before installing.'
    }
    Start-Process -FilePath $source -ArgumentList '-install'
} catch {
    Write-Host $_ -ForegroundColor Red
    Read-Host 'Press Enter to close'
    exit 1
}
