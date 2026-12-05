@echo off
cd /d "%~dp0"
if not exist "LanPCMonitor.exe" goto missing
start "" "LanPCMonitor.exe" -install
exit /b 0
:missing
echo Extract the COMPLETE agent ZIP, then run this file again.
pause
exit /b 1
