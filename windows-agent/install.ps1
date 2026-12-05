#Requires -RunAsAdministrator
$ErrorActionPreference = 'Stop'
$taskName = 'DeviceMonitor'
$source = Join-Path $PSScriptRoot 'LanPCMonitor.exe'
if (-not (Test-Path -LiteralPath $source -PathType Leaf)) {
    throw 'Place LanPCMonitor.exe next to install.ps1.'
}
if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) {
    throw 'LanPCMonitor is already installed. See the README for reconfiguration.'
}
$directory = Join-Path $env:ProgramFiles 'DeviceMonitor'
if (Test-Path -LiteralPath $directory) {
    throw 'The install directory already exists. Check it before installing.'
}
New-Item -Path $directory -ItemType Directory | Out-Null
$exe = Join-Path $directory 'LanPCMonitor.exe'
$data = Join-Path $directory 'data'
Copy-Item -LiteralPath $source -Destination $exe
New-Item -Path $data -ItemType Directory | Out-Null
& icacls.exe $data /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE -ne 0) {
    throw 'Could not restrict access to the configuration and queue directory.'
}
& $exe -data $data -configure
if ($LASTEXITCODE -ne 0) {
    throw "Configuration failed. Remove $directory before retrying."
}
$action = New-ScheduledTaskAction -Execute $exe -Argument ('-background -data "' + $data + '"')
$trigger = New-ScheduledTaskTrigger -AtStartup
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Settings $settings -User 'SYSTEM' -RunLevel Highest | Out-Null
Start-ScheduledTask -TaskName $taskName
Write-Host 'LanPCMonitor is installed and scheduled to start at boot.'
