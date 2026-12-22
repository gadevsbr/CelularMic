<div align="center">

# 🎙️ CelularMic

**Seu celular é o microfone do PC. Sem limites.**

Sem conta, sem assinatura, sem limite de tempo, sem anúncio.
O áudio anda só na sua rede local — nada vai para a internet.

[![CI](https://github.com/gadevsbr/CelularMic/actions/workflows/ci.yml/badge.svg)](https://github.com/gadevsbr/CelularMic/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/gadevsbr/CelularMic)](https://github.com/gadevsbr/CelularMic/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
![Windows](https://img.shields.io/badge/PC-Windows-blue)
![Android](https://img.shields.io/badge/celular-Android%208%2B-3DDC84)

<img src="https://github.com/gadevsbr/CelularMic/releases/download/v1.0.0/preview-pc.png" alt="Janela do CelularMic no PC" width="820">

</div>

## O que é

Ficou sem microfone no fone? O CelularMic transforma o microfone do seu
celular no microfone do Windows: Discord, OBS, jogos e qualquer programa
enxergam um microfone comum chamado **CABLE Output**.

Dois jeitos de conectar:

- **App Android** (recomendado): funciona com a **tela apagada**, acha o PC
  sozinho na rede, pareia com um código de 6 dígitos e transmite por UDP
  em quadros de 10 ms — o menor atraso.
- **Navegador do celular**: aponte a câmera para o QR code da janela do PC.
  Sem instalar nada; funciona também no iPhone (tela precisa ficar aberta).

## Recursos

**App Android** (~60 KB, sem AndroidX)
- Serviço em primeiro plano: transmite com a tela apagada, notificação com botão de parar
- Descoberta automática do PC na rede + pareamento por código
- Silenciar, **push-to-talk**, volume do mic até 200%
- **Porta de ruído** (corta chiado no silêncio)
- **Modo voz** (cancelamento de eco/ruído do Android) ou **som limpo** para gravar
- Medidor de nível, tempo de rede (RTT) e contador de pacotes

**PC** (um `.exe` único em Go, sem instalar runtime)
- Janela nativa (Win32 puro, sem cgo): status, código, QR code, medidor
  de nível segmentado, estatísticas e controles de mute/volume
- Passa-alta de 80 Hz (corta ronco de mesa/vento) + limiter suave
- Buffer inteligente que segura o atraso baixo e conta pacotes perdidos
- `-gravar arquivo.wav` grava tudo que entra; `-console` roda sem janela

## Download e instalação

Baixe o **`CelularMic-Setup.exe`** na página de
[**Releases**](https://github.com/gadevsbr/CelularMic/releases)
(ou o zip, se preferir os arquivos soltos).

**No PC (uma vez)**
1. Rode o **`CelularMic-Setup.exe`** e clique em **Instalar agora**.
   Ele copia o programa, baixa e instala o
   [VB-CABLE](https://vb-audio.com/Cable/) (driver gratuito da VB-Audio
   que cria o microfone virtual, silencioso, aceitando o pedido de
   administrador) e cria atalhos com ícone na área de trabalho e no
   menu Iniciar.
2. **Reinicie o PC** se ele pedir — o driver só vale depois do reinício.
3. Se o SmartScreen avisar (exe sem assinatura paga):
   **Mais informações → Executar assim mesmo**.

**No celular (uma vez)**
1. Instale o **`CelularMic.apk`** (permita fontes desconhecidas).
2. Ao conectar a primeira vez, permita **microfone** e **notificações**.

## Como usar

1. Abra o **CelularMic** no PC. Se o firewall perguntar, **Permitir acesso**
   (rede privada).
2. No app, toque em **Procurar PC na rede**, digite o **código de 6 dígitos**
   da janela do PC e toque em **Conectar e transmitir**.
3. No Discord/OBS/jogo, escolha o microfone **`CABLE Output`**.
4. Pode apagar a tela do celular. 🎉

Pelo navegador: QR code da janela → aviso de certificado →
**Avançado → Continuar** (o certificado é gerado localmente pelo seu PC;
o navegador só libera o microfone em HTTPS) → **Ligar microfone**.

> **Dicas:** fone no PC evita eco. Cabo USB com **ancoragem USB** ligada
> baixa o atraso em relação ao Wi-Fi. Celular perto da boca, como mic de mesa.

## Como funciona

```mermaid
flowchart LR
    subgraph Celular
        A[App Android<br/>AudioRecord 48 kHz] -->|UDP 10 ms| B
        C[Navegador<br/>getUserMedia] -->|WebSocket| B
    end
    subgraph PC Windows
        B[CelularMic.exe<br/>jitter buffer + DSP] -->|waveOut| D[CABLE Input]
        D --> E[CABLE Output<br/>microfone virtual]
    end
    E --> F[Discord / OBS / jogos]
```

- **Descoberta:** broadcast UDP na porta 8445; o PC responde com nome e porta.
- **Pareamento:** código de 6 dígitos novo a cada abertura do exe; sessão
  aleatória por conexão. Sem o código, ninguém na rede conecta.
- **Áudio:** PCM 16 bits, 48 kHz, mono (768 kbps na rede local).
  Lacunas pequenas viram silêncio do mesmo tamanho para o relógio do
  microfone virtual não pular.
- **Microfone virtual:** o Windows só aceita mic virtual via driver, por
  isso o VB-CABLE (gratuito/donationware, da VB-Audio — não faz parte
  deste repositório; o instalador baixa do site oficial).

Detalhes do protocolo em [`docs/PROTOCOLO.md`](docs/PROTOCOLO.md).

## Estrutura do repositório

```
pc/                     Programa do PC (Go puro, sem cgo)
  main.go               servidor, buffer, janela/console
  gui_windows.go        janela nativa Win32 + GDI desenhada à mão
  udp.go                descoberta + áudio do app
  ws.go                 WebSocket do modo navegador (RFC 6455 à mão)
  dsp.go                passa-alta, limiter, gravador WAV
  audio_windows.go      saída via winmm (waveOut) p/ o CABLE Input
android/                App Android (Java puro, sem AndroidX/Gradle)
  src/.../MainActivity.java   interface
  src/.../MicService.java     captura + transmissão (tela apagada)
  build-apk.sh          javac + d8 + aapt2 + apksigner
  make-icon.py          gera o ícone (Pillow)
installer/              CelularMic-Setup.exe (driver + atalhos com ícone)
Instalar-CelularMic.bat alternativa manual ao instalador
docs/PROTOCOLO.md       especificação do protocolo de rede
```

## Compilar do código

**PC** (Go 1.23+):
```bash
cd pc
go test ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -H windowsgui" -o ../CelularMic.exe .
```

**Android** (JDK 17 + SDK com `platforms;android-34` e `build-tools;34.0.0`):
```bash
./android/build-apk.sh   # gera CelularMic.apk na raiz
```

O CI compila os três e roda os testes a cada push; tags `v*` publicam
uma Release com instalador, zip, exe e APK.

## Problemas comuns

| Sintoma | Causa provável |
|---|---|
| App não acha o PC | Exe fechado, Wi-Fi diferente ou firewall bloqueou. Abra o exe, mesmo Wi-Fi, permita no firewall. |
| "Código errado" | O código muda a cada abertura do exe. Use o da janela atual. |
| Programas não veem `CABLE Output` | VB-CABLE não instalado ou PC não reiniciado. Rode o instalador de novo. |
| Som picotando | Wi-Fi fraco. Aproxime do roteador ou use cabo (ancoragem USB). A janela mostra os pacotes perdidos. |
| App para com a tela apagada | Economia de bateria do fabricante: Configurações → Apps → CelularMic → Bateria → **Sem restrições**. |
| Eco (os outros ouvem o jogo) | Som saindo em caixa perto do celular. Use fone. |

## Limites honestos

- Atraso típico: app no Wi-Fi algo como 60–120 ms; navegador um pouco
  mais. Ótimo para Discord, jogo e gravação; não é monitoramento ao vivo.
- Um celular por vez. Conectar outro substitui o anterior.
- App só Android 8+. iPhone usa o modo navegador.

## Roadmap

- [ ] Cliente iOS nativo
- [ ] Opus para redes fracas
- [ ] Atalho global de mute/push-to-talk no PC
- [ ] Bandeja do sistema (minimizar para a tray)

## Contribuindo

Issues e PRs são bem-vindos — veja [`CONTRIBUTING.md`](CONTRIBUTING.md).

## Licença

[MIT](LICENSE) © 2026 Mateus Braga (GaDevs).
O VB-CABLE é um produto da [VB-Audio Software](https://vb-audio.com/Cable/),
distribuído como donationware pelos seus próprios termos.
