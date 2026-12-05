@echo off
setlocal
cd /d "%~dp0"
title LanPCMonitor Collector
if exist "%~dp0LanPCMonitor-Collector.exe" (
  start "" "%~dp0LanPCMonitor-Collector.exe"
  exit /b 0
)
set "log_directory=%LOCALAPPDATA%\LanPCMonitor"
if not defined LOCALAPPDATA set "log_directory=%TEMP%\LanPCMonitor"
if not exist "%log_directory%" mkdir "%log_directory%"
set "LANMONITOR_STARTUP_LOG=%log_directory%\collector-launcher.log"
>"%LANMONITOR_STARTUP_LOG%" echo LanPCMonitor collector launcher diagnostics
if errorlevel 1 goto log_error
if not exist "setup_collector.py" goto missing_files
if not exist "server.py" goto missing_files
if not exist "dashboard.html" goto missing_files
set "PYTHONIOENCODING=utf-8"
where python >nul 2>nul
if errorlevel 1 goto pylauncher
>>"%LANMONITOR_STARTUP_LOG%" echo Checking python from PATH
python -c "import sys; print(sys.version); print(sys.executable); sys.exit(0 if sys.version_info >= (3,10) else 1)" >>"%LANMONITOR_STARTUP_LOG%" 2>&1
if errorlevel 1 goto pylauncher
python -u "%~dp0setup_collector.py" >>"%LANMONITOR_STARTUP_LOG%" 2>&1
if not errorlevel 1 exit /b 0
:pylauncher
where py >nul 2>nul
if errorlevel 1 goto failed
>>"%LANMONITOR_STARTUP_LOG%" echo Checking py -3
py -3 -c "import sys; print(sys.version); print(sys.executable); sys.exit(0 if sys.version_info >= (3,10) else 1)" >>"%LANMONITOR_STARTUP_LOG%" 2>&1
if errorlevel 1 goto failed
py -3 -u "%~dp0setup_collector.py" >>"%LANMONITOR_STARTUP_LOG%" 2>&1
if not errorlevel 1 exit /b 0
goto failed
:missing_files
>>"%LANMONITOR_STARTUP_LOG%" echo Extract the COMPLETE source collector ZIP before running this launcher.
>>"%LANMONITOR_STARTUP_LOG%" echo Required files: setup_collector.py, server.py, dashboard.html.
:failed
>>"%LANMONITOR_STARTUP_LOG%" echo Source startup requires Python 3.10+ with Tcl/Tk. The standalone Windows EXE includes its runtime.
>>"%LANMONITOR_STARTUP_LOG%" echo Python installer: https://www.python.org/downloads/windows/
powershell -NoProfile -STA -Command "Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.MessageBox]::Show(('LanPCMonitor could not start. The error log will open.' + [Environment]::NewLine + $env:LANMONITOR_STARTUP_LOG), 'LanPCMonitor startup error') | Out-Null"
start "" notepad.exe "%LANMONITOR_STARTUP_LOG%"
type "%LANMONITOR_STARTUP_LOG%"
pause
exit /b 1
:log_error
echo Could not write the startup log. Check permissions for "%log_directory%".
pause
exit /b 1
