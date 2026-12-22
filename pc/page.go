package main

// Página que o celular abre. Captura o microfone com getUserMedia,
// reamostra para 48 kHz mono num AudioWorklet e manda PCM16 por
// WebSocket em blocos de 20 ms. Sem app para instalar, sem conta,
// sem limite de tempo: o áudio só anda na rede local.

const pageHTML = `<!DOCTYPE html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=1, user-scalable=no">
<title>CelularMic</title>
<style>
  * { box-sizing: border-box; -webkit-tap-highlight-color: transparent; }
  body { margin:0; font-family: system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
         background:#0d1117; color:#e6edf3; padding:20px 16px 40px; }
  h1 { font-size:26px; margin:8px 0 2px; }
  .sub { color:#8b949e; margin:0 0 20px; font-size:14px; }
  #status { padding:12px 14px; border-radius:12px; background:#161b22; border:1px solid #30363d;
            font-size:15px; margin-bottom:16px; min-height:48px; }
  #status.on { border-color:#238636; }
  #status.err { border-color:#da3633; }
  button { width:100%; padding:18px; font-size:19px; font-weight:700; border:0; border-radius:14px;
           background:#238636; color:#fff; margin-bottom:12px; }
  button.stop { background:#da3633; }
  button.mute { background:#21262d; color:#e6edf3; border:1px solid #30363d; font-size:16px; padding:14px; }
  button.mute.muted { background:#9e6a03; border-color:#9e6a03; color:#fff; }
  .meter { height:16px; background:#161b22; border:1px solid #30363d; border-radius:8px;
           overflow:hidden; margin:6px 0 18px; }
  #level { height:100%; width:0%; background:linear-gradient(90deg,#238636,#d29922,#da3633);
           transition:width 60ms linear; }
  label { display:block; font-size:14px; color:#8b949e; margin:14px 0 6px; }
  input[type=range] { width:100%; height:36px; }
  .row { display:flex; align-items:center; gap:10px; margin-top:16px; font-size:15px; }
  .row input { width:22px; height:22px; }
  .hint { color:#8b949e; font-size:13px; line-height:1.55; margin-top:22px; }
  #codeWrap { display:none; margin-bottom:14px; }
  #code { width:100%; padding:14px; font-size:20px; text-align:center; letter-spacing:4px;
          border-radius:12px; border:1px solid #30363d; background:#161b22; color:#e6edf3; }
</style>
</head>
<body>
<h1>🎙️ CelularMic</h1>
<p class="sub">Este celular vira o microfone do PC. Sem limite de tempo.</p>

<div id="status">Toque em "Ligar microfone" para começar.</div>

<div id="codeWrap">
  <label for="code">Código mostrado na janela do PC</label>
  <input id="code" inputmode="numeric" maxlength="6" placeholder="000000">
</div>

<button id="toggle">Ligar microfone</button>
<button id="mute" class="mute" disabled>🔇 Silenciar</button>

<label>Nível da voz</label>
<div class="meter"><div id="level"></div></div>

<label for="gain">Volume do microfone: <span id="gainVal">100%</span></label>
<input id="gain" type="range" min="0" max="200" value="100">

<div class="row">
  <input id="filters" type="checkbox" checked>
  <span>Cancelar eco e ruído (recomendado p/ Discord e jogo)</span>
</div>

<p class="hint">
  Deixe esta tela aberta e o celular desbloqueado enquanto usa.
  No PC, escolha o microfone <b>CABLE Output</b> no Discord, OBS ou no jogo.
  Use fone no PC para não dar eco. O áudio anda só na sua rede local.
</p>

<script>
"use strict";
var token = new URLSearchParams(location.search).get("t") || "";
var statusEl = document.getElementById("status");
var toggleBtn = document.getElementById("toggle");
var muteBtn = document.getElementById("mute");
var levelEl = document.getElementById("level");
var gainEl = document.getElementById("gain");
var gainVal = document.getElementById("gainVal");
var filtersEl = document.getElementById("filters");
if (!token) document.getElementById("codeWrap").style.display = "block";

var micOn = false, muted = false;
var ctx = null, stream = null, node = null, ws = null, wakeLock = null;
var reconnectTimer = null;

function setStatus(msg, cls) {
  statusEl.textContent = msg;
  statusEl.className = cls || "";
}

var workletCode = [
  "class CelularMic extends AudioWorkletProcessor {",
  "  constructor() {",
  "    super();",
  "    this.ratio = sampleRate / 48000;",
  "    this.inBuf = [];",
  "    this.readPos = 0;",
  "    this.out = [];",
  "    this.gain = 1;",
  "    this.muted = false;",
  "    this.port.onmessage = (e) => {",
  "      if (e.data.gain !== undefined) this.gain = e.data.gain;",
  "      if (e.data.muted !== undefined) this.muted = e.data.muted;",
  "    };",
  "  }",
  "  flush() {",
  "    var pcm = new Int16Array(960);",
  "    var peak = 0;",
  "    for (var i = 0; i < 960; i++) {",
  "      var v = this.muted ? 0 : this.out[i] * this.gain;",
  "      if (v > 1) v = 1; if (v < -1) v = -1;",
  "      var a = Math.abs(v); if (a > peak) peak = a;",
  "      pcm[i] = Math.round(v * 32767);",
  "    }",
  "    this.out = [];",
  "    this.port.postMessage({ pcm: pcm.buffer, peak: peak }, [pcm.buffer]);",
  "  }",
  "  process(inputs) {",
  "    var ch = inputs[0] && inputs[0][0];",
  "    if (!ch) return true;",
  "    for (var i = 0; i < ch.length; i++) this.inBuf.push(ch[i]);",
  "    while (this.readPos + this.ratio < this.inBuf.length) {",
  "      var idx = Math.floor(this.readPos);",
  "      var frac = this.readPos - idx;",
  "      var v = this.inBuf[idx] * (1 - frac) + this.inBuf[idx + 1] * frac;",
  "      this.out.push(v);",
  "      this.readPos += this.ratio;",
  "      if (this.out.length >= 960) this.flush();",
  "    }",
  "    var drop = Math.floor(this.readPos);",
  "    if (drop > 0) { this.inBuf.splice(0, drop); this.readPos -= drop; }",
  "    return true;",
  "  }",
  "}",
  "registerProcessor('celularmic', CelularMic);"
].join("\n");

function connectWS() {
  var t = token || document.getElementById("code").value.trim();
  ws = new WebSocket("wss://" + location.host + "/ws?t=" + encodeURIComponent(t));
  ws.binaryType = "arraybuffer";
  ws.onopen = function () {
    if (micOn) setStatus("🟢 Transmitindo para o PC. Pode falar!", "on");
  };
  ws.onclose = function () {
    if (micOn) {
      setStatus("Conexão caiu. Tentando reconectar...", "err");
      clearTimeout(reconnectTimer);
      reconnectTimer = setTimeout(connectWS, 1200);
    }
  };
  ws.onerror = function () { try { ws.close(); } catch (e) {} };
}

async function start() {
  var t = token || document.getElementById("code").value.trim();
  if (!t) { setStatus("Digite o código mostrado na janela do PC.", "err"); return; }
  toggleBtn.disabled = true;
  setStatus("Pedindo permissão do microfone...");
  try {
    var f = filtersEl.checked;
    stream = await navigator.mediaDevices.getUserMedia({
      audio: {
        echoCancellation: f,
        noiseSuppression: f,
        autoGainControl: f,
        channelCount: 1
      }
    });
    ctx = new (window.AudioContext || window.webkitAudioContext)({ sampleRate: 48000 });
    await ctx.resume();
    var blob = new Blob([workletCode], { type: "application/javascript" });
    await ctx.audioWorklet.addModule(URL.createObjectURL(blob));
    var src = ctx.createMediaStreamSource(stream);
    node = new AudioWorkletNode(ctx, "celularmic");
    node.port.onmessage = function (e) {
      levelEl.style.width = Math.min(100, Math.round(e.data.peak * 140)) + "%";
      if (ws && ws.readyState === 1 && ws.bufferedAmount < 131072) {
        ws.send(e.data.pcm);
      }
    };
    node.port.postMessage({ gain: gainEl.value / 100, muted: muted });
    var silent = ctx.createGain();
    silent.gain.value = 0;
    src.connect(node);
    node.connect(silent);
    silent.connect(ctx.destination);
    micOn = true;
    connectWS();
    try { wakeLock = await navigator.wakeLock.request("screen"); } catch (e) {}
    toggleBtn.textContent = "Desligar microfone";
    toggleBtn.className = "stop";
    muteBtn.disabled = false;
    setStatus("Conectando ao PC...");
  } catch (err) {
    setStatus("Não consegui abrir o microfone: " + err.message +
      ". Confira a permissão do navegador e tente de novo.", "err");
    stopTracks();
  }
  toggleBtn.disabled = false;
}

function stopTracks() {
  if (stream) stream.getTracks().forEach(function (tr) { tr.stop(); });
  stream = null;
  if (ctx) { ctx.close().catch(function () {}); ctx = null; }
  node = null;
}

function stop() {
  micOn = false;
  clearTimeout(reconnectTimer);
  if (ws) { try { ws.close(); } catch (e) {} ws = null; }
  stopTracks();
  if (wakeLock) { wakeLock.release().catch(function () {}); wakeLock = null; }
  levelEl.style.width = "0%";
  toggleBtn.textContent = "Ligar microfone";
  toggleBtn.className = "";
  muteBtn.disabled = true;
  setStatus("Microfone desligado.");
}

toggleBtn.addEventListener("click", function () { micOn ? stop() : start(); });

muteBtn.addEventListener("click", function () {
  muted = !muted;
  muteBtn.textContent = muted ? "🔊 Ativar som" : "🔇 Silenciar";
  muteBtn.className = "mute" + (muted ? " muted" : "");
  if (node) node.port.postMessage({ muted: muted });
  if (micOn) setStatus(muted ? "🔇 Silenciado. O PC não está ouvindo." :
    "🟢 Transmitindo para o PC. Pode falar!", muted ? "" : "on");
});

gainEl.addEventListener("input", function () {
  gainVal.textContent = gainEl.value + "%";
  if (node) node.port.postMessage({ gain: gainEl.value / 100 });
});

filtersEl.addEventListener("change", function () {
  if (micOn) setStatus("O filtro muda na próxima vez que ligar o microfone.");
});

document.addEventListener("visibilitychange", async function () {
  if (micOn && document.visibilityState === "visible") {
    try { wakeLock = await navigator.wakeLock.request("screen"); } catch (e) {}
    if (ctx && ctx.state === "suspended") ctx.resume();
  }
});
</script>
</body>
</html>
`
