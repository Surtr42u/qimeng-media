@echo off
rem ============================================================
rem _server-common.cmd - SINGLE source of truth for starting the
rem backend locally. All launcher bats are thin wrappers that call
rem this file - env vars and the security-sensitive dev-mode line
rem live HERE only (converged 2026-09-22; see REVIEW-20260922 4.1).
rem
rem Usage:   _server-common.cmd [console^|nobrowser^|desktop]
rem   console   = visible window, banner + ready-to-copy LAN URLs;
rem               browser is opened manually (no auto-open).
rem   nobrowser = visible backend console, no browser; a start
rem               banner (timestamp + LAN URLs) is appended to
rem               server\console.log, then server output appends
rem               there too (background use).
rem   desktop   = desktop shell: ensure the backend is running
rem               (auto-detect runtime-endpoint.json or start headless
rem               with automatic free-port fallback), wait for it,
rem               then launch the Tauri shell exe.
rem
rem File name and all text below stay ASCII on purpose (legacy
rem codepage safety - Chinese echoes garble under native codepage;
rem ALSO sqlc parses .sql files, not this one - unrelated).
rem ============================================================

setlocal enabledelayedexpansion
cd /d "%~dp0server"
set QIMENG_DATA_DIR=%~dp0qimeng-data
set QIMENG_LOG_DIR=%~dp0server\logs
rem Dev-mode passwordless login (user agreement: local daily use
rem stays passwordless; see docs/HANDOVER.md user agreements).
rem MUST be off for production/remote deployment (docs/SECURITY.md "Dev mode").
set QIMENG_AUTH_DEV_MODE=1
rem Pin the SPA dist path to this checkout: the default is relative to the
rem server working directory, but a stale process started from elsewhere
rem would silently fall back to the embedded M1 page. Absolute here keeps
rem every launcher mode on the installed web build.
set QIMENG_WEB_STATIC_DIR=%~dp0web\dist
set DESKTOP_EXE=%~dp0desktop\src-tauri\target\release\qimeng-media-desktop.exe
set QIMENG_ACTIVE_PORT=8420
rem Optional machine-local env overrides (gitignored by .env.*, e.g. QIMENG_INGEST_LOCAL_ROOTS).
if exist "%~dp0.env.local.cmd" call "%~dp0.env.local.cmd"

if /i "%~1"=="nobrowser" goto nobrowser
if /i "%~1"=="desktop" goto desktop

rem ---------------- console mode (manual browser) ----------------
title Qimeng Media Server

rem No browser auto-open in any mode: the operator opens the URL manually.
call :ensure_binary
if errorlevel 1 pause
if errorlevel 1 exit /b 1
call :detect_running_backend
if not errorlevel 1 (
    echo ================================================================
    echo   Qimeng Media Server is ALREADY RUNNING ^(port !QIMENG_ACTIVE_PORT!^)
    echo ================================================================
    echo.
    echo  [INFO] Existing backend detected on port !QIMENG_ACTIVE_PORT!.
    echo  [INFO] No second process was started against qimeng-data.
    echo.
    echo  -------- Ready-to-copy addresses --------
    echo    This PC : http://127.0.0.1:!QIMENG_ACTIVE_PORT!
    for /f "tokens=2 delims=:" %%a in ('ipconfig ^| findstr /i "IPv4"') do (
        set ip=%%a
        set ip=!ip: =!
        echo    LAN     : http://!ip!:!QIMENG_ACTIVE_PORT!
    )
    echo  -----------------------------------------
    echo.
    pause
    exit /b 0
)
call :ensure_listen_port
if errorlevel 1 exit /b !errorlevel!

echo ================================================================
echo   Qimeng Media Server (port !QIMENG_ACTIVE_PORT!)
echo ================================================================
echo.
if not "!QIMENG_ACTIVE_PORT!"=="8420" (
    echo  [INFO] Default port 8420 was unavailable; switched to free port !QIMENG_ACTIVE_PORT!.
    echo.
)
echo  Starting the installed cloud-built backend (please wait
echo  until you see the JSON log line with "HTTP" below)
echo.
echo  The web UI will NOT open automatically. Open the address
echo  below manually when the server is ready.
echo.
echo  -------- Ready-to-copy addresses --------
echo    This PC : http://127.0.0.1:!QIMENG_ACTIVE_PORT!
for /f "tokens=2 delims=:" %%a in ('ipconfig ^| findstr /i "IPv4"') do (
    set ip=%%a
    set ip=!ip: =!
    echo    LAN     : http://!ip!:!QIMENG_ACTIVE_PORT!
)
echo  -----------------------------------------
echo.
echo  NOTE: 172.x.x.x and 192.168.56.x are virtual adapters -
echo        usually you want the OTHER 192.168.x.x one.
echo  If Windows Firewall pops up, CHECK "Private networks"
echo  and click [Allow access] - otherwise phone cannot connect!
echo.
echo  To stop the server: close this window (or press Ctrl+C)
echo ================================================================
echo.

qimeng-server.exe
pause
exit /b 0

rem ---------------- nobrowser mode (headless backend) -----------------
:nobrowser
title Qimeng Backend
call :ensure_binary
if errorlevel 1 exit /b 1
rem Repeated shortcut clicks must reuse the healthy backend, not start a
rem second process against the same data directory and listening port.
rem Probes runtime-endpoint.json first, then preferred port (/readyz + /api/v1/instance).
call :detect_running_backend
if not errorlevel 1 (
    set "QIMENG_BACKEND_READY_URL=http://127.0.0.1:!QIMENG_ACTIVE_PORT!/readyz"
    echo [headless] backend already running; no second process started.
    goto backend_monitor
)
call :ensure_listen_port
if errorlevel 1 exit /b !errorlevel!
echo [start] qimeng-server.exe on port !QIMENG_ACTIVE_PORT! - keep this console open for backend output.
call :log_banner
qimeng-server.exe
set "BACKEND_EXIT_CODE=%errorlevel%"
title Qimeng Backend - STOPPED
echo.
echo [stopped] Backend exited. Exit code: %BACKEND_EXIT_CODE%
pause
exit /b %BACKEND_EXIT_CODE%

:backend_monitor
rem An already-running backend may have no console of its own. Keep this
rem plain console visible and show readiness without restarting the server.
echo [status] This console monitors the existing backend on port !QIMENG_ACTIVE_PORT!.
echo [status] Closing this monitor does not stop the existing backend.
powershell -NoProfile -Command "$pollSeconds=3; $previous=''; while($true){ $state='NOT READY'; try { if((Invoke-WebRequest -UseBasicParsing $env:QIMENG_BACKEND_READY_URL -TimeoutSec 2).StatusCode -eq 200){$state='RUNNING'} } catch {}; if($state -ne $previous){Write-Host ('[backend] '+$state); $previous=$state}; Start-Sleep -Seconds $pollSeconds }"
exit /b 0

rem ---------------- desktop mode (Tauri shell) ----------------
:desktop
call :detect_running_backend
if errorlevel 1 (
    echo [desktop] backend not running - starting headless backend...
    call :ensure_binary
    if errorlevel 1 (
        pause
        exit /b 1
    )
    call :ensure_listen_port
    if errorlevel 1 exit /b !errorlevel!
    call :log_banner
    start "qimeng-server" /min cmd /c "qimeng-server.exe >> console.log 2>&1"
    rem Wait (up to ~60s) until the backend answers, checking both the
    rem selected port and runtime-endpoint.json in case Go auto-fallback
    rem switched ports during a bind race.
    call :wait_desktop_backend
    if errorlevel 1 (
        echo [ERROR] backend did not come up within 60s - see server\console.log
        pause
        exit /b 1
    )
    echo [desktop] backend is up on port !QIMENG_ACTIVE_PORT!.
) else (
    echo [desktop] backend already running on port !QIMENG_ACTIVE_PORT!.
)
if not exist "%DESKTOP_EXE%" (
    echo [ERROR] desktop shell not built yet. Build it once with:
    echo     cd desktop
    echo     npm install
    echo     npm run icon   ^(first build only^)
    echo     npm run build
    pause
    exit /b 1
)
if not "!QIMENG_ACTIVE_PORT!"=="8420" (
    start "" "%DESKTOP_EXE%" --server-url "http://127.0.0.1:!QIMENG_ACTIVE_PORT!"
) else (
    start "" "%DESKTOP_EXE%"
)
exit /b 0

rem ---------------- shared helpers ----------------
rem Builds run in GitHub Actions (build-pc.yml), per the user's cloud-only
rem build agreement. Launch the verified installed exe; never rebuild here.
rem AI updates the exe AND web/dist together and records the exact revision.
:ensure_binary
if exist "qimeng-server.exe" exit /b 0
echo.
echo [ERROR] Cloud-built backend is missing. Ask AI to deploy the PC bundle.
exit /b 1

rem Probe <DataDir>\runtime-endpoint.json first (verifying instanceId when
rem recorded), then preferred port (from QIMENG_LISTEN or default 8420), then
rem deterministic fallback pool (QIMENG_FALLBACK_PORTS or 18420, 28420, 38420)
rem via /readyz and /api/v1/instance. Exits 0 and sets QIMENG_ACTIVE_PORT when
rem a healthy Qimeng backend is already running.
:detect_running_backend
set "DETECTED_PORT="
for /f "usebackq delims=" %%p in (`powershell -NoProfile -Command "$ports=New-Object System.Collections.Generic.List[int]; $epPort=0; $epInst=''; $ep=Join-Path $env:QIMENG_DATA_DIR 'runtime-endpoint.json'; if(Test-Path -LiteralPath $ep){ try{ $j=ConvertFrom-Json (Get-Content -LiteralPath $ep -Raw); $p=[int]$j.port; if($p -ge 1 -and $p -le 65535){ $epPort=$p; $ports.Add($p) }; if(($j.instanceId -is [string]) -and (-not [string]::IsNullOrWhiteSpace($j.instanceId))){ $epInst=$j.instanceId.Trim() } }catch{} }; $pref=8420; $lv=$env:QIMENG_LISTEN; if(-not [string]::IsNullOrWhiteSpace($lv)){ $lv=$lv.Trim(); if($lv -match '^(\d{1,5})$' -or $lv -match ':(\d{1,5})$'){ $cand=[int]$Matches[1]; if($cand -ge 1 -and $cand -le 65535){ $pref=$cand } } }; if(-not $ports.Contains($pref)){ $ports.Add($pref) }; $pool=@(18420,28420,38420); if(-not [string]::IsNullOrWhiteSpace($env:QIMENG_FALLBACK_PORTS)){ $custom=New-Object System.Collections.Generic.List[int]; foreach($tok in ($env:QIMENG_FALLBACK_PORTS -split ',')){ $t=$tok.Trim(); if($t -match '^\d{1,5}$'){ $cp=[int]$t; if($cp -ge 1 -and $cp -le 65535 -and $cp -ne 18421 -and (-not $custom.Contains($cp))){ $custom.Add($cp) } } }; $pool=$custom.ToArray() }; foreach($fp in $pool){ if(-not $ports.Contains($fp)){ $ports.Add($fp) } }; foreach($p in $ports){ try{ $r=Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 ('http://127.0.0.1:'+$p+'/readyz') -TimeoutSec 2; if($r.StatusCode -eq 200){ $ir=Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 ('http://127.0.0.1:'+$p+'/api/v1/instance') -TimeoutSec 2; if($ir.StatusCode -eq 200){ $inst=ConvertFrom-Json $ir.Content; if(($inst.instanceId -is [string]) -and (-not [string]::IsNullOrWhiteSpace($inst.instanceId)) -and ($inst.version -is [string]) -and (-not [string]::IsNullOrWhiteSpace($inst.version))){ if($p -eq $epPort -and $epInst -ne '' -and $inst.instanceId.Trim() -ne $epInst){ continue }; Write-Output $p; exit 0 } } } }catch{} }; exit 1"`) do set "DETECTED_PORT=%%p"
if defined DETECTED_PORT (
    set "QIMENG_ACTIVE_PORT=!DETECTED_PORT!"
    exit /b 0
)
exit /b 1

rem Wait up to 60s for the newly started desktop backend and capture the
rem final port from runtime-endpoint.json, active port, or deterministic
rem fallback pool (/readyz + /api/v1/instance, verifying instanceId when present).
:wait_desktop_backend
set "READY_PORT="
for /f "usebackq delims=" %%p in (`powershell -NoProfile -Command "$ep=Join-Path $env:QIMENG_DATA_DIR 'runtime-endpoint.json'; $basePort=[int]$env:QIMENG_ACTIVE_PORT; $pool=@(18420,28420,38420); if(-not [string]::IsNullOrWhiteSpace($env:QIMENG_FALLBACK_PORTS)){ $custom=New-Object System.Collections.Generic.List[int]; foreach($tok in ($env:QIMENG_FALLBACK_PORTS -split ',')){ $t=$tok.Trim(); if($t -match '^\d{1,5}$'){ $cp=[int]$t; if($cp -ge 1 -and $cp -le 65535 -and $cp -ne 18421 -and (-not $custom.Contains($cp))){ $custom.Add($cp) } } }; $pool=$custom.ToArray() }; for($i=0;$i -lt 120;$i++){ $cands=New-Object System.Collections.Generic.List[int]; $epPort=0; $epInst=''; if(Test-Path -LiteralPath $ep){ try{ $j=ConvertFrom-Json (Get-Content -LiteralPath $ep -Raw); $p=[int]$j.port; if($p -ge 1 -and $p -le 65535){ $epPort=$p; $cands.Add($p) }; if(($j.instanceId -is [string]) -and (-not [string]::IsNullOrWhiteSpace($j.instanceId))){ $epInst=$j.instanceId.Trim() } }catch{} }; if(-not $cands.Contains($basePort)){ $cands.Add($basePort) }; foreach($fp in $pool){ if(-not $cands.Contains($fp)){ $cands.Add($fp) } }; foreach($p in $cands){ try{ $r=Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 ('http://127.0.0.1:'+$p+'/readyz') -TimeoutSec 2; if($r.StatusCode -eq 200){ $ir=Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 ('http://127.0.0.1:'+$p+'/api/v1/instance') -TimeoutSec 2; if($ir.StatusCode -eq 200){ $inst=ConvertFrom-Json $ir.Content; if(($inst.instanceId -is [string]) -and (-not [string]::IsNullOrWhiteSpace($inst.instanceId)) -and ($inst.version -is [string]) -and (-not [string]::IsNullOrWhiteSpace($inst.version))){ if($p -eq $epPort -and $epInst -ne '' -and $inst.instanceId.Trim() -ne $epInst){ continue }; Write-Output $p; exit 0 } } } }catch{} }; Start-Sleep -Milliseconds 500 }; exit 1"`) do set "READY_PORT=%%p"
if defined READY_PORT (
    set "QIMENG_ACTIVE_PORT=!READY_PORT!"
    exit /b 0
)
exit /b 1

rem Windows NAT driver (winnat) can reserve port 8420 (WSAEACCES). Run the
rem preflight with -AutoFallback before starting a NEW server process so an
rem occupied or reserved port automatically switches to a free random port.
rem PowerShell 7.1+ (pwsh) is required deliberately - no 5.1 fallback.
:ensure_listen_port
where pwsh.exe >nul 2>nul
if errorlevel 1 (
    echo.
    echo [ERROR] PowerShell 7.1 or newer ^(pwsh.exe^) is required for the listen-port preflight.
    echo [ERROR] Install PowerShell 7.1+ from https://aka.ms/powershell and put "pwsh" in PATH.
    echo [ERROR] Backend was NOT started.
    echo.
    pause
    exit /b 4
)
set "PORT_FILE=%TEMP%\qimeng-port-%RANDOM%-%RANDOM%.txt"
if exist "!PORT_FILE!" del /f /q "!PORT_FILE!" >nul 2>&1
pwsh -NoProfile -ExecutionPolicy Bypass -File "%~dp0tools\ensure-listen-port.ps1" -AutoFallback -PortFile "!PORT_FILE!"
set "PREFLIGHT_EXIT=!errorlevel!"
if not "!PREFLIGHT_EXIT!"=="0" (
    if exist "!PORT_FILE!" del /f /q "!PORT_FILE!" >nul 2>&1
    echo.
    echo [ERROR] Listen-port preflight failed ^(exit !PREFLIGHT_EXIT!^).
    echo [ERROR] Backend was NOT started. Read the message above.
    echo.
    pause
    exit /b !PREFLIGHT_EXIT!
)
if exist "!PORT_FILE!" (
    set /p QIMENG_ACTIVE_PORT=<"!PORT_FILE!"
    del /f /q "!PORT_FILE!" >nul 2>&1
)
set "QIMENG_PORT_AUTO_FALLBACK=1"
rem Preserve any custom host prefix in QIMENG_LISTEN (e.g. 127.0.0.1:8420 -> 127.0.0.1:<active>).
for /f "usebackq delims=" %%l in (`powershell -NoProfile -Command "$p=$env:QIMENG_ACTIVE_PORT.Trim(); $lv=$env:QIMENG_LISTEN; if([string]::IsNullOrWhiteSpace($lv)){ Write-Output (':'+$p) } elseif($lv.Trim() -match '^(.*):(\d{1,5})$'){ Write-Output ($Matches[1]+':'+$p) } else { Write-Output (':'+$p) }"`) do set "QIMENG_LISTEN=%%l"
exit /b 0

rem log_banner appends a start banner (timestamp + ready-to-copy URLs)
rem to server\console.log so the headless backend "outputs" the LAN
rem addresses somewhere a human can find them (2026-10-04 user request).
:log_banner
>> console.log echo ========================================================
>> console.log echo   [%date% %time%] Qimeng backend starting (headless, port !QIMENG_ACTIVE_PORT!)
>> console.log echo   This PC : http://127.0.0.1:!QIMENG_ACTIVE_PORT!
for /f "tokens=2 delims=:" %%a in ('ipconfig ^| findstr /i "IPv4"') do (
    set ip=%%a
    set ip=!ip: =!
    >> console.log echo   LAN     : http://!ip!:!QIMENG_ACTIVE_PORT!
)
>> console.log echo   (172.x / 192.168.56.x = virtual adapters, usually unusable)
>> console.log echo ========================================================
exit /b 0
