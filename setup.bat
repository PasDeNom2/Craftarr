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

rem Fuseau horaire de Windows (format IANA) pour les taches planifiees, s'il n'est pas deja choisi
findstr /r /c:"^TZ=." .env >nul 2>&1
if errorlevel 1 (
  for /f "usebackq delims=" %%T in (`powershell -NoProfile -Command "[void][Windows.Globalization.Calendar,Windows.Globalization,ContentType=WindowsRuntime]; (New-Object Windows.Globalization.Calendar).GetTimeZone()" 2^>nul`) do (
    >>.env echo.
    >>.env echo TZ=%%T
  )
)

if not exist data mkdir data

echo Construction et demarrage de Craftarr (quelques minutes la premiere fois)...
docker compose up -d --build --wait
if errorlevel 1 goto :fail

set "UI_PORT="
for /f "tokens=2 delims==" %%P in ('findstr /b "UI_PORT=" .env') do set "UI_PORT=%%P"
if not defined UI_PORT set "UI_PORT=1024"

echo.
echo Craftarr est pret : http://localhost:%UI_PORT%
docker compose exec -T backend wget -qO- http://127.0.0.1:3000/api/auth/setup-needed 2>nul | findstr /c:"\"needed\":true" >nul
if not errorlevel 1 (
  echo Jeton pour creer le compte administrateur :
  docker compose logs --no-log-prefix backend | findstr /c:"Jeton de configuration"
)
goto :end

:fail
echo.
echo L'installation n'a pas abouti. Details : docker compose logs backend
if not defined CI pause
exit /b 1

:end
if not defined CI pause
