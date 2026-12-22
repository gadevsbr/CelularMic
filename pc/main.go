// CelularMic: usa o celular como microfone do PC, sem limites de tempo ou conta.
//
// O celular abre uma página servida por este programa (rede local, HTTPS com
// certificado próprio), captura o microfone e transmite PCM 48 kHz mono por
// WebSocket. No PC, o áudio é injetado no "CABLE Input" do VB-CABLE, então
// qualquer programa enxerga o "CABLE Output" como um microfone comum.
package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	sampleRate   = 48000
	chunkSamples = 960 // 20 ms
	chunkBytes   = chunkSamples * 2
	targetBuffer = chunkBytes * 3  // 60 ms antes de começar a tocar
	maxBuffer    = chunkBytes * 10 // 200 ms: acima disso corta p/ não atrasar
	trimBuffer   = chunkBytes * 5  // volta para 100 ms
)

// ---------- buffer circular simples (bytes PCM) ----------

type ring struct {
	mu      sync.Mutex
	buf     []byte
	dropped int64
}

func (r *ring) push(p []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > maxBuffer*2 {
		excess := len(r.buf) - maxBuffer
		r.buf = append([]byte(nil), r.buf[excess:]...)
		r.dropped += int64(excess)
	}
}

func (r *ring) pop(n int) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buf) < n {
		return nil
	}
	out := make([]byte, n)
	copy(out, r.buf[:n])
	r.buf = append([]byte(nil), r.buf[n:]...)
	return out
}

func (r *ring) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.buf)
}

func (r *ring) trimTo(max int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buf) > max {
		excess := len(r.buf) - max
		r.buf = append([]byte(nil), r.buf[excess:]...)
		r.dropped += int64(excess)
	}
}

// ---------- estado global ----------

type server struct {
	token    string
	ring     *ring
	dsp      *dsp
	recorder *wavRecorder

	sinkMu  sync.RWMutex
	sink    Sink
	monitor atomic.Bool

	packets    atomic.Int64
	samples    atomic.Int64
	lost       atomic.Int64
	duplicates atomic.Int64
	rmsBits    atomic.Uint64
	udpSession atomic.Uint32
	pcGainBits atomic.Uint64 // ganho do PC (janela), 1.0 = 100%
	pcMuted    atomic.Bool
	pttMode    atomic.Bool // push-to-talk no PC (segurar F8)
	pttHeld    atomic.Bool
	jitterBits atomic.Uint64 // jitter estimado da rede (ms, float64)
	pairToken  string        // token de pareamento lembrado (persistido)
	lastPCM    []byte        // último quadro p/ PLC (protegido por mu)

	mu          sync.Mutex
	client      net.Conn
	clientIP    string
	source      string // "app" (Android nativo) ou "web" (navegador)
	lastSeen    time.Time
	seqInit     bool
	expectedSeq uint32
	lastLog     string
}

func (s *server) addLog(msg string) {
	s.mu.Lock()
	s.lastLog = msg
	s.mu.Unlock()
	fmt.Println(msg)
}

func (s *server) currentSink() Sink {
	s.sinkMu.RLock()
	defer s.sinkMu.RUnlock()
	return s.sink
}

// switchSink troca a saída entre microfone virtual e alto-falantes.
func (s *server) switchSink(monitor bool) error {
	newSink, err := openSink(monitor)
	if err != nil {
		return err
	}
	s.sinkMu.Lock()
	old := s.sink
	s.sink = newSink
	s.sinkMu.Unlock()
	s.monitor.Store(monitor)
	if old != nil {
		old.Close()
	}
	return nil
}

func (s *server) pcGain() float64 {
	v := math.Float64frombits(s.pcGainBits.Load())
	if v == 0 {
		return 1
	}
	return v
}

func (s *server) setRMS(v float64) { s.rmsBits.Store(math.Float64bits(v)) }
func (s *server) rms() float64     { return math.Float64frombits(s.rmsBits.Load()) }

func (s *server) onAudio(p []byte) {
	// Garante múltiplo de 2 bytes (PCM16).
	if len(p)%2 == 1 {
		p = p[:len(p)-1]
	}
	if len(p) == 0 {
		return
	}
	var sum float64
	n := len(p) / 2
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(p[i*2:]))) / 32768.0
		sum += v * v
	}
	s.setRMS(math.Sqrt(sum / float64(n)))
	s.packets.Add(1)
	s.samples.Add(int64(n))
	s.ring.push(p)
}

// feeder entrega blocos de 20 ms para a saída de áudio, com silêncio quando
// o celular não está transmitindo (o microfone virtual fica sempre ativo).
func (s *server) feeder() {
	silence := make([]byte, chunkBytes)
	started := false
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		s.expireClient()
		if !started {
			if s.ring.len() < s.adaptiveTarget() {
				s.emit(silence)
				continue
			}
			started = true
		}
		if s.ring.len() > maxBuffer {
			s.ring.trimTo(trimBuffer)
		}
		chunk := s.ring.pop(chunkBytes)
		if chunk == nil {
			chunk = silence
			// Sem dados por um tempo: volta a esperar o buffer encher,
			// para não ficar tocando picotado quando o celular voltar.
			started = false
		}
		s.emit(chunk)
	}
}

// emit aplica o processamento (passa-alta + limiter), grava se pedido
// e injeta no microfone virtual.
func (s *server) emit(chunk []byte) {
	processed := s.dsp.process(chunk)
	// Mute/ganho do PC (controles da janela).
	if s.pcMuted.Load() || (s.pttMode.Load() && !s.pttHeld.Load()) {
		processed = make([]byte, len(processed))
	} else if g := s.pcGain(); g != 1 {
		out := make([]byte, len(processed))
		for i := 0; i+1 < len(processed); i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(processed[i:]))) * g
			if v > 32767 {
				v = 32767
			}
			if v < -32768 {
				v = -32768
			}
			binary.LittleEndian.PutUint16(out[i:], uint16(int16(v)))
		}
		processed = out
	}
	s.recorder.Write(processed)
	_ = s.currentSink().Write(processed)
}

// ---------- HTTP ----------

func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(pageHTML))
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ip := s.clientIP
	source := s.source
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":         true,
		"saida":      s.currentSink().Name(),
		"celular":    ip,
		"fonte":      source,
		"pacotes":    s.packets.Load(),
		"amostras":   s.samples.Load(),
		"perdidos":   s.lost.Load(),
		"duplicados": s.duplicates.Load(),
		"nivel_rms":  s.rms(),
		"buffer_ms":  s.ring.len() * 1000 / (sampleRate * 2),
		"descartado": s.ring.dropped,
		"taxa_hz":    sampleRate,
		"versao":     "1.2.0",
	})
}

// adaptiveTarget: buffer inicial conforme o jitter medido da rede
// (40 ms em rede limpa, até 160 ms em Wi-Fi ruim).
func (s *server) adaptiveTarget() int {
	j := math.Float64frombits(s.jitterBits.Load())
	ms := 40 + j*2
	if ms < 40 {
		ms = 40
	}
	if ms > 160 {
		ms = 160
	}
	return int(ms) * sampleRate * 2 / 1000
}

// expireClient limpa o estado se o celular sumiu sem avisar (BYE).
func (s *server) expireClient() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clientIP != "" && time.Since(s.lastSeen) > 6*time.Second {
		s.clientIP = ""
		s.source = ""
		s.udpSession.Store(0)
		s.seqInit = false
	}
}

// loadOrCreatePairToken: token que o app guarda para reconectar sem
// digitar o código de novo. Fica em %APPDATA%\CelularMic (ou ~/.config).
func loadOrCreatePairToken() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	dir = filepath.Join(dir, "CelularMic")
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "pareamento.txt")
	if data, err := os.ReadFile(path); err == nil {
		tok := strings.TrimSpace(string(data))
		if len(tok) >= 16 {
			return tok
		}
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := fmt.Sprintf("%x", b)
	_ = os.WriteFile(path, []byte(tok), 0o600)
	return tok
}

// rotatePairToken esquece o celular pareado (novo token).
func (s *server) rotatePairToken() {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	_ = os.Remove(filepath.Join(dir, "CelularMic", "pareamento.txt"))
	s.mu.Lock()
	s.pairToken = loadOrCreatePairToken()
	s.mu.Unlock()
}

func lanIPs() []net.IP {
	var ips []net.IP
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil {
				ips = append(ips, ip4)
			}
		}
	}
	return ips
}

func makeToken() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(b)%1000000)
}

func main() {
	initConsole()
	port := flag.Int("port", 8443, "porta HTTPS da página do celular (modo navegador)")
	udpPort := flag.Int("udp", udpPortDefault, "porta UDP do app Android")
	discoveryPort := flag.Int("descoberta", discoveryPortDefault, "porta UDP de descoberta do PC pelo app")
	monitor := flag.Bool("monitor", false, "tocar nos alto-falantes (teste) em vez do CABLE Input")
	check := flag.Bool("check", false, "só verificar se o VB-CABLE está instalado e sair")
	record := flag.String("gravar", "", "gravar tudo que entra num arquivo WAV (ex.: -gravar teste.wav)")
	noFilter := flag.Bool("sem-filtro", false, "desligar passa-alta de 80 Hz e limiter")
	console := flag.Bool("console", false, "rodar no console em vez da janela (Windows)")
	flag.Parse()

	devices := listOutputDevices()
	cable := findCable(devices)

	if *check {
		var b strings.Builder
		b.WriteString("Saídas de áudio encontradas:\n")
		for _, d := range devices {
			b.WriteString(" - " + d + "\n")
		}
		if cable != "" {
			b.WriteString("VB-CABLE: OK (" + cable + ")\n")
			fmt.Print(b.String())
			_ = os.WriteFile("CelularMic-check.txt", []byte(b.String()), 0o644)
			return
		}
		b.WriteString("VB-CABLE: NAO ENCONTRADO\n")
		fmt.Print(b.String())
		_ = os.WriteFile("CelularMic-check.txt", []byte(b.String()), 0o644)
		os.Exit(2)
	}

	sink, err := openSink(*monitor)
	if err != nil {
		showError("CelularMic", "Erro ao abrir a saída de áudio: "+err.Error())
		os.Exit(1)
	}
	defer func() { _ = sink }()

	ips := lanIPs()
	cert, err := loadOrCreateCert(ips)
	if err != nil {
		fmt.Println("Erro no certificado local:", err)
		os.Exit(1)
	}

	s := &server{token: makeToken(), ring: &ring{}, sink: sink, dsp: newDSP(!*noFilter), pairToken: loadOrCreatePairToken()}
	s.monitor.Store(*monitor || cable == "")
	s.pcGainBits.Store(math.Float64bits(1))
	if *record != "" {
		rec, err := newWAVRecorder(*record)
		if err != nil {
			fmt.Println("Não consegui criar o arquivo de gravação:", err)
			os.Exit(1)
		}
		s.recorder = rec
		defer rec.Close()
		fmt.Println("Gravando o áudio que entra em:", *record)
	}
	// Ctrl+C fecha a gravação direito (corrige o cabeçalho do WAV).
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		fmt.Println()
		fmt.Println("Encerrando...")
		s.recorder.Close()
		s.currentSink().Close()
		os.Exit(0)
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/saude", s.handleHealth)

	addr := fmt.Sprintf(":%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		showError("CelularMic", fmt.Sprintf(
			"Não consegui abrir a porta %d. Talvez outro CelularMic já esteja aberto. Feche o outro e tente de novo.\n\n%v", *port, err))
		os.Exit(1)
	}

	var urls []string
	mainURL := ""
	for _, ip := range ips {
		url := fmt.Sprintf("https://%s:%d/?t=%s", ip, *port, s.token)
		urls = append(urls, url)
		if mainURL == "" && !strings.HasPrefix(ip.String(), "169.254.") {
			mainURL = url
		}
	}
	if mainURL == "" && len(urls) > 0 {
		mainURL = urls[0]
	}

	go s.feeder()
	if *udpPort > 0 {
		go s.serveUDP(*udpPort)
	}
	if *discoveryPort > 0 {
		go s.serveDiscovery(*discoveryPort, *udpPort)
	}
	srv := &http.Server{Handler: mux}
	go func() {
		if err := srv.ServeTLS(ln, cert.certFile, cert.keyFile); err != nil {
			s.addLog("Servidor HTTPS encerrado: " + err.Error())
		}
	}()

	// Janela nativa no Windows; console com -console ou fora do Windows.
	if !*console && runGUI(s, guiInfo{
		code: s.token, mainURL: mainURL, urls: urls,
		cableFound: cable != "", recordPath: *record,
	}) {
		s.recorder.Close()
		s.currentSink().Close()
		return
	}
	go s.statusLoop()

	fmt.Println("==============================================")
	fmt.Println(" CelularMic - celular como microfone do PC")
	fmt.Println("==============================================")
	fmt.Println("Saída de áudio:", s.currentSink().Name())
	if cable == "" && !*monitor {
		fmt.Println()
		fmt.Println("ATENÇÃO: o VB-CABLE não foi encontrado.")
		fmt.Println("Sem ele, o som sai nos alto-falantes (modo teste) e os")
		fmt.Println("programas NÃO enxergam o celular como microfone.")
		fmt.Println("Rode o Instalar-CelularMic.bat uma vez e reinicie o PC.")
	}
	fmt.Println()
	fmt.Println("=== APP ANDROID (recomendado: tela apagada, menos atraso) ===")
	fmt.Println("Abra o app CelularMic no celular, toque em")
	fmt.Println("\"Procurar PC na rede\" e digite este código:")
	fmt.Println()
	fmt.Println("        CÓDIGO:", s.token)
	fmt.Println()
	fmt.Println("=== OU PELO NAVEGADOR DO CELULAR (sem instalar app) ===")
	fmt.Println("Aponte a câmera para o QR code ou abra o endereço:")
	fmt.Println()

	for _, url := range urls {
		fmt.Println("  ", url)
	}
	if len(ips) == 0 {
		fmt.Println("   Nenhuma rede local encontrada. Conecte o PC no Wi-Fi/cabo.")
	}
	if mainURL != "" {
		if qr, err := qrcode.New(mainURL, qrcode.Medium); err == nil {
			fmt.Println()
			fmt.Print(qr.ToSmallString(false))
		}
	}
	fmt.Println()
	fmt.Println("O navegador do celular vai avisar que o certificado não é")
	fmt.Println("confiável: é esperado (certificado local, gerado neste PC).")
	fmt.Println("Toque em Avançado > Continuar. Depois toque em")
	fmt.Println("\"Ligar microfone\" e permita o uso do microfone.")
	fmt.Println()
	fmt.Println("Nos programas (Discord, OBS, LoL...), escolha o microfone:")
	fmt.Println("   CABLE Output")
	fmt.Println()
	fmt.Println("Deixe esta janela aberta. Ctrl+C para encerrar.")
	fmt.Println("----------------------------------------------")

	select {}
}

func (s *server) statusLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	lastPackets := int64(-1)
	for range ticker.C {
		s.mu.Lock()
		ip := s.clientIP
		source := s.source
		s.mu.Unlock()
		p := s.packets.Load()
		if p == lastPackets && ip == "" {
			continue
		}
		lastPackets = p
		if ip == "" {
			fmt.Println("[status] aguardando o celular conectar...")
			continue
		}
		level := int(s.rms() * 100)
		bar := strings.Repeat("#", min(level, 30))
		fmt.Printf("[status] %s %s | nível %3d%% %-30s | buffer %d ms | perdidos %d\n",
			source, ip, level, bar, s.ring.len()*1000/(sampleRate*2), s.lost.Load())
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
