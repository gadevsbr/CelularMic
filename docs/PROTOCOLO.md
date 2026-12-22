# Protocolo de rede do CelularMic

Tudo roda na rede local. Nenhum dado sai para a internet.
Áudio em todos os transportes: **PCM 16 bits little-endian, 48 kHz, mono**.

## Portas

| Porta | Transporte | Uso |
|---|---|---|
| 8445 | UDP | Descoberta do PC pelo app |
| 8444 | UDP | Pareamento, áudio e ping do app Android |
| 8443 | TCP/HTTPS | Página + WebSocket do modo navegador |

Todas podem ser trocadas por flags do exe (`-descoberta`, `-udp`, `-port`).

## Descoberta (UDP 8445)

O app envia broadcast para `255.255.255.255:8445`:

```
CELULARMIC_DISCOVER v1
```

O PC responde (unicast) para quem perguntou:

```
CELULARMIC_PC <porta-udp> <nome-do-pc>
```

O IP do PC é o endereço de origem da resposta.

## Pareamento e sessão (UDP 8444)

Mensagens de texto UTF-8:

```
HELLO <código-6-dígitos> <nome do aparelho>   ->  OK <sessão> <token>   |   ERRO codigo
PING  <sessão> <timestamp-ms>                 ->  PONG <timestamp-ms>
BYE   <sessão>
```

- O código é gerado a cada abertura do exe e mostrado na janela.
- A sessão é um `uint32` aleatório, válido até o `BYE` ou um novo `HELLO`.
- Um celular por vez: um novo `HELLO` válido substitui a sessão anterior.

## Áudio do app (UDP 8444, binário)

Quadros de 10 ms (480 amostras = 960 bytes de payload):

```
offset  tamanho  campo
0       2        magic "CM"
2       1        versão do protocolo (2)
3       1        flags (reservado, 0)
4       4        sessão (uint32 big-endian)
8       4        sequência (uint32 big-endian, começa em 0)
12      4        timestamp ms desde o início (uint32 big-endian)
16      960      PCM16 little-endian
```

Regras do receptor:

- Pacote de sessão diferente da atual é descartado.
- Sequência atrasada/duplicada é descartada e contada.
- Lacuna de até 5 quadros vira silêncio do mesmo tamanho (o relógio do
  microfone virtual não pula); lacuna maior é tratada como pausa.
- Perdas são contadas e mostradas na janela.

## Modo navegador (HTTPS 8443)

- `GET /` — página que captura o microfone (`getUserMedia` +
  `AudioWorklet`, reamostragem para 48 kHz mono).
- `GET /ws?t=<código>` — WebSocket (RFC 6455); frames binários com
  PCM16 em blocos de 20 ms (960 amostras).
- `GET /saude` — JSON com estado: fonte, pacotes, perdidos, nível RMS,
  buffer em ms e versão.
- O certificado TLS é autoassinado, gerado e guardado no PC
  (`%APPDATA%\CelularMic`), porque o navegador só libera o microfone
  em contexto seguro.

## Processamento no PC

1. Jitter buffer: começa a tocar com 60 ms acumulados; acima de 200 ms
   corta para 100 ms para o atraso não crescer.
2. Passa-alta de 80 Hz (um polo) — corta ronco e vento.
3. Limiter suave acima de 0,9 — ganho alto não distorce.
4. Mute/volume do PC (controles da janela).
5. Saída `waveOut` (winmm) para o **CABLE Input** do VB-CABLE;
   os programas leem o **CABLE Output** como microfone.
   Sem o VB-CABLE, cai para os alto-falantes (modo teste/monitor).

## Modo econômico (Opus)

Com o toggle ligado no app (Android 10+), o byte de flags vale `1` e o
payload é um quadro Opus de 20 ms (48 kHz mono, ~32 kbps) em vez de
PCM. O PC decodifica com um decodificador puro em Go. Flags `0` é o
PCM de sempre; os dois podem alternar entre sessões.
