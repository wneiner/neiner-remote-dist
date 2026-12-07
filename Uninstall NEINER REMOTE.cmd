@echo off
cd /d "%~dp0"
set NR_CMD=1
if exist "neiner-remote.exe" goto run
if exist "%ProgramFiles%\NeinerRemote\neiner-remote.exe" goto installed
echo.
echo Couldn't find NEINER//REMOTE here. Right-click the zip, choose Extract All, then double-click Uninstall again.
echo.
pause
exit /b 1

:installed
"%ProgramFiles%\NeinerRemote\neiner-remote.exe" uninstall
if errorlevel 1 pause
exit /b

:run
neiner-remote.exe uninstall
if errorlevel 1 pause
exit /b
