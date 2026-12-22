# Changelog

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
