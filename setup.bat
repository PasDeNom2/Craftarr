@echo off
rem Installe ou met a jour Craftarr (Windows, Docker Desktop). Peut etre relance sans risque.
setlocal
cd /d "%~dp0"

where docker >nul 2>&1
if errorlevel 1 (
  echo Erreur : Docker Desktop n'est pas installe - https://www.docker.com/products/docker-desktop/
  goto :fail
)
docker info >nul 2>&1
if errorlevel 1 (
  echo Erreur : Docker ne repond pas. Demarrez Docker Desktop, attendez qu'il soit pret, puis relancez.
  goto :fail
)

if not exist .env copy .env.example .env >nul

rem Fuseau horaire de Windows (format IANA) pour les automatisations, s'il n'est pas deja choisi
findstr /r /c:"^TZ=." .env >nul 2>&1
if errorlevel 1 (
  for /f "usebackq delims=" %%T in (`powershell -NoProfile -Command "[void][Windows.Globalization.Calendar,Windows.Globalization,ContentType=WindowsRuntime]; (New-Object Windows.Globalization.Calendar).GetTimeZone()" 2^>nul`) do (
    >>.env echo.
    >>.env echo TZ=%%T
  )
)

echo Construction de Craftarr (quelques minutes la premiere fois)...
docker compose build
if errorlevel 1 goto :fail
echo Demarrage...
rem --remove-orphans : retire les conteneurs de l'interface 2.x (leurs donnees ne sont pas touchees)
docker compose up -d --no-build --wait --remove-orphans
if errorlevel 1 goto :fail

set "UI_PORT="
for /f "tokens=2 delims==" %%P in ('findstr /b "UI_PORT=" .env') do set "UI_PORT=%%P"
if not defined UI_PORT set "UI_PORT=1024"
for /f "tokens=2 delims=:" %%P in ("%UI_PORT%") do set "UI_PORT=%%P"

rem Code affiche seulement tant qu'aucun compte n'existe
set "CODE="
curl -fs http://localhost:%UI_PORT%/api/setup 2>nul | findstr /c:"\"needed\":true" >nul
if not errorlevel 1 (
  for /f "tokens=2 delims==" %%C in ('docker compose logs --no-log-prefix craftarr ^| powershell -NoProfile -Command "$input | Where-Object { $_ -match '=([A-Z0-9]+-[A-Z0-9]+)\s*$' } | ForEach-Object { 'x=' + $Matches[1] } | Select-Object -Last 1"') do set "CODE=%%C"
)
echo.
if defined CODE (
  echo Craftarr est pret. Creez votre compte : http://localhost:%UI_PORT%/#code=%CODE%
  echo Code de premier demarrage : %CODE%
) else (
  echo Craftarr est pret : http://localhost:%UI_PORT%
)
goto :end

:fail
echo.
echo L'installation n'a pas abouti. Details : docker compose logs craftarr
if not defined CI pause
exit /b 1

:end
if not defined CI pause
