@echo off
cd /d "%~dp0"
set NR_CMD=1
if not exist "neiner-remote.exe" goto missing
neiner-remote.exe install
if errorlevel 1 pause
exit /b

:missing
echo.
echo Setup couldn't find its files. Right-click the zip, choose Extract All, then double-click Install again.
echo.
pause
exit /b 1
