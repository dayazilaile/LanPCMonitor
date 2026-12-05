@echo off
setlocal
cd /d "%~dp0"
title LanPCMonitor Collector
if not exist "setup_collector.py" goto missing_files
if not exist "server.py" goto missing_files
if not exist "dashboard.html" goto missing_files
set "log_directory=%LOCALAPPDATA%\LanPCMonitor"
if not defined LOCALAPPDATA set "log_directory=%TEMP%\LanPCMonitor"
if not exist "%log_directory%" mkdir "%log_directory%"
set "bootstrap_log=%log_directory%\collector-startup.log"
> "%bootstrap_log%" echo LanPCMonitor collector startup
if errorlevel 1 goto log_error
py -3 -c "import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)" >nul 2>&1
if not errorlevel 1 goto use_py
python -c "import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)" >nul 2>&1
if not errorlevel 1 goto use_python
echo Python 3.10 or newer was not found.
echo Install Python from https://www.python.org/downloads/windows/
echo Enable Tcl/Tk and Add Python to PATH, then run this file again.
pause
exit /b 1

:use_py
py -3 -u setup_collector.py >> "%bootstrap_log%" 2>&1
goto finished

:use_python
python -u setup_collector.py >> "%bootstrap_log%" 2>&1

:finished
set "result=%errorlevel%"
if "%result%"=="0" exit /b 0
echo.
echo The collector settings window failed to start or stopped unexpectedly.
echo Full error details:
type "%bootstrap_log%"
echo.
echo Startup log:
echo "%bootstrap_log%"
echo If tkinter is missing, repair Python and enable Tcl/Tk.
echo Opening the log in Notepad. Keep it for troubleshooting.
start "" notepad.exe "%bootstrap_log%"
pause
exit /b %result%

:missing_files
echo Extract the COMPLETE collector ZIP before running start-collector.bat.
echo This folder must contain setup_collector.py, server.py and dashboard.html.
pause
exit /b 1

:log_error
echo Could not write the startup log. Check permissions for:
echo "%log_directory%"
pause
exit /b 1
