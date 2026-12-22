@echo off
setlocal EnableExtensions
title Instalar CelularMic
cd /d "%~dp0"
set "LOG=%USERPROFILE%\Desktop\CelularMic-log.txt"
echo ==== Instalar CelularMic %DATE% %TIME% ==== >> "%LOG%"

echo ==============================================
echo  Instalar CelularMic
echo  Celular como microfone do PC, sem limites.
echo ==============================================
echo.

if not exist "%~dp0CelularMic.exe" (
  echo ERRO: CelularMic.exe nao esta nesta pasta.
  echo Extraia o zip inteiro antes de rodar o instalador.
  echo ERRO: exe ausente >> "%LOG%"
  pause
  exit /b 1
)

echo [1/3] Verificando o microfone virtual (VB-CABLE)...
"%~dp0CelularMic.exe" --check >> "%LOG%" 2>&1
if not errorlevel 1 goto :cable_ok

echo       Nao encontrado. Vou baixar do site oficial da VB-Audio
echo       e abrir o instalador do driver.
echo.
echo [2/3] Baixando VB-CABLE (gratis, site oficial)...
powershell -NoProfile -ExecutionPolicy Bypass -Command "[Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12; Invoke-WebRequest -Uri 'https://download.vb-audio.com/Download_CABLE/VBCABLE_Driver_Pack46.zip' -OutFile '%TEMP%\VBCABLE_Driver_Pack46.zip'"
if errorlevel 1 goto :download_fail
powershell -NoProfile -ExecutionPolicy Bypass -Command "Expand-Archive -Force -Path '%TEMP%\VBCABLE_Driver_Pack46.zip' -DestinationPath '%TEMP%\VBCABLE'"
if errorlevel 1 goto :download_fail
echo       Download OK. >> "%LOG%"

echo.
echo       Vai abrir o instalador do VB-CABLE pedindo permissao
echo       de administrador. Clique em SIM e depois no botao
echo       "Install Driver" da janela dele.
echo.
pause
powershell -NoProfile -ExecutionPolicy Bypass -Command "Start-Process -FilePath '%TEMP%\VBCABLE\VBCABLE_Setup_x64.exe' -Verb RunAs -Wait"
echo       Instalador do VB-CABLE fechou. >> "%LOG%"
echo.
echo       O driver so passa a valer depois de REINICIAR o PC.
set /p REINICIAR="Reiniciar agora? (S/N) "
if /i "%REINICIAR%"=="S" shutdown /r /t 10 /c "CelularMic: reiniciando para ativar o microfone virtual"
goto :shortcut

:download_fail
echo.
echo ERRO: nao consegui baixar o VB-CABLE.
echo Confira a internet e tente de novo, ou baixe manualmente em
echo https://vb-audio.com/Cable/ e instale o VBCABLE_Setup_x64.exe
echo como administrador. Depois rode este instalador de novo.
echo ERRO: download do VB-CABLE falhou >> "%LOG%"
pause
exit /b 1

:cable_ok
echo       VB-CABLE ja instalado. Nada para baixar.
echo VB-CABLE ja presente >> "%LOG%"

:shortcut
echo.
echo [3/3] Criando atalho na area de trabalho...
powershell -NoProfile -ExecutionPolicy Bypass -Command "$s=(New-Object -ComObject WScript.Shell).CreateShortcut('%USERPROFILE%\Desktop\CelularMic.lnk'); $s.TargetPath='%~dp0CelularMic.exe'; $s.WorkingDirectory='%~dp0'; $s.Save()"
echo Atalho criado >> "%LOG%"

echo.
echo ==============================================
echo  Pronto!
echo.
echo  Como usar:
echo   1. Abra o CelularMic (atalho na area de trabalho).
echo   2. Se o Windows perguntar do firewall, clique em
echo      "Permitir acesso" (rede privada).
echo   3. Instale o CelularMic.apk no celular Android
echo      (permita instalar de fontes desconhecidas).
echo   4. No app, toque em "Procurar PC na rede", digite
echo      o codigo de 6 digitos da janela do PC e conecte.
echo      Funciona com a tela do celular apagada.
echo   5. No Discord/OBS/jogo, escolha o microfone
echo      "CABLE Output".
echo.
echo   Sem app tambem da: aponte a camera do celular para
echo   o QR code da janela do PC e use pelo navegador.
echo ==============================================
echo.
pause
endlocal
