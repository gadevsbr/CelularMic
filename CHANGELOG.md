# Changelog

## v1.3.0 — 2026-12-23

Qualidade de áudio, a partir da análise do vídeo de demonstração (voz
cortada em ~8 kHz, volume baixo e irregular, picos clipando):

- **Captura limpa fullband como padrão** no Android (`UNPROCESSED`/`MIC`,
  sem o processamento de "ligação" que cortava os agudos). O modo voz
  (anti-eco) continua disponível como opção, desligado por padrão.
- **Opus 64 kbps ligado por padrão** (Android 10+), com fallback
  automático para PCM. Antes era opcional a 32 kbps.
- **DSP novo no PC**: passa-alta de 90 Hz, EQ de presença (+3,5 dB em
  4 kHz), compressor 3:1 com makeup, AGC lento mirando nível consistente
  e limiter com teto em -1 dB. Acaba o "voz baixa mas clipando".

## v1.2.1 — 2026-12-22

- Ícone do CelularMic na barra de título da janela (antes vinha o ícone genérico do Windows).
- Card "Como usar": botões "Iniciar com Windows" e "Esquecer celular pareado" não cortam mais o texto nem sobrepõem a linha de status.
- Emojis removidos dos botões da janela e da página do navegador.

## v1.2.0 — 2026-12-22

- **Correção do travamento da janela** após alguns minutos: a goroutine
  da GUI agora fica travada na thread do SO que criou a janela
  (`runtime.LockOSThread`); sem isso o Go podia migrá-la e a fila de
  mensagens do Windows parava de ser entregue.
- **Reconexão automática + pareamento lembrado**: o app guarda um token
  e reconecta sozinho (com redescoberta do PC) sem digitar código.
- **Bandeja do sistema** (fechar minimiza), **iniciar com o Windows**,
  **atalhos globais**: Ctrl+Shift+M silencia, Ctrl+Shift+P liga o
  push-to-talk (segurar F8).
- **Áudio**: PLC (perda de pacote vira repetição com fade, não silêncio),
  buffer adaptativo pelo jitter medido e **modo econômico Opus**
  opcional no app (Android 10+, 32 kbps) com decodificador puro em Go.
- **Assinatura estável do APK** via keystore fixa em secret do CI:
  atualizações instalam por cima a partir desta versão. Quem veio da
  v1.1.0 ou anterior precisa desinstalar uma vez (assinatura antiga era
  gerada a cada build).

## v1.1.0 — 2026-12-22

- **CelularMic-Setup.exe**: instalador de um clique na mesma identidade
  visual — copia o programa, baixa e instala o driver VB-CABLE
  silencioso do site oficial, cria atalhos com ícone na área de
  trabalho e no menu Iniciar, registra desinstalador e oferece
  reiniciar/abrir ao terminar.
- **Página do projeto** no GitHub Pages:
  https://gadevsbr.github.io/CelularMic/

## v1.0.0 — 2026-12-22

Primeira versão pública.

### App Android
- Transmite o microfone para o PC com a tela apagada (serviço em
  primeiro plano + notificação com botão de parar)
- Descoberta automática do PC na rede e pareamento por código de 6 dígitos
- UDP em quadros de 10 ms, ping/RTT e contador de pacotes
- Silenciar, push-to-talk, volume até 200%, porta de ruído
- Modo voz (eco/ruído) ou som limpo; medidor de nível segmentado
- Java puro, sem AndroidX: APK de ~60 KB, Android 8+

### PC (Windows)
- Janela nativa Win32 desenhada à mão (sem cgo): status, código, QR code,
  medidor de nível, estatísticas, mute/volume e troca de saída
- Modo navegador por QR code (Android/iPhone, sem instalar app)
- Passa-alta de 80 Hz + limiter suave; jitter buffer com contagem de perdas
- `-gravar arquivo.wav`, `-console`, `-monitor`, `-check`
- Instalador que baixa o VB-CABLE oficial e cria atalho
