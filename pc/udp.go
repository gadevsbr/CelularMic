package main

// Transporte UDP do app Android (v2): menor atraso que o WebSocket,
// funciona com a tela do celular apagada.
//
// Descoberta (porta 8445): o app manda broadcast "CELULARMIC_DISCOVER"
// e o PC responde "CELULARMIC_PC <porta-udp> <nome-do-pc>".
//
// Áudio (porta 8444):
//   texto  "HELLO <código> <nome do aparelho>" -> "OK <sessão>" ou "ERRO codigo"
//   texto  "PING <sessão> <t>"                 -> "PONG <t>" (mede o RTT)
//   texto  "BYE <sessão>"
//   binário: 'C' 'M' versão flags | sessão u32 | seq u32 | timestamp u32 | PCM16
//            (inteiros big-endian; payload típico: 10 ms = 480 amostras)

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/opus"
)

const (
	discoveryPortDefault = 8445
	udpPortDefault       = 8444
	udpHeaderSize        = 16
)

func (s *server) serveDiscovery(port int, udpPort int) {
	conn, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
	if err != nil {
		fmt.Println("[descoberta] não consegui abrir a porta", port, "-", err)
		return
	}
	defer conn.Close()
	host, _ := os.Hostname()
	buf := make([]byte, 512)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			return
		}
		if strings.HasPrefix(string(buf[:n]), "CELULARMIC_DISCOVER") {
			reply := fmt.Sprintf("CELULARMIC_PC %d %s", udpPort, host)
			_, _ = conn.WriteTo([]byte(reply), addr)
		}
	}
}

func (s *server) serveUDP(port int) {
	conn, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
	if err != nil {
		fmt.Println("[app] não consegui abrir a porta UDP", port, "-", err)
		return
	}
	defer conn.Close()
	buf := make([]byte, 4096)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			return
		}
		packet := make([]byte, n)
		copy(packet, buf[:n])
		s.handleUDPPacket(conn, addr, packet)
	}
}

func (s *server) handleUDPPacket(conn net.PacketConn, addr net.Addr, packet []byte) {
	// Pacote binário de áudio?
	if len(packet) > udpHeaderSize && packet[0] == 'C' && packet[1] == 'M' {
		session := binary.BigEndian.Uint32(packet[4:8])
		seq := binary.BigEndian.Uint32(packet[8:12])
		if session == 0 || session != s.udpSession.Load() {
			return // sessão antiga ou não pareada
		}
		s.touchApp(addr)
		payload := packet[udpHeaderSize:]
		if packet[3]&1 != 0 { // flags bit0: quadro Opus de 20 ms
			pcm, err := s.decodeOpus(payload)
			if err != nil {
				return
			}
			payload = pcm
		}
		s.onUDPSeq(seq, binary.BigEndian.Uint32(packet[12:16]), payload)
		return
	}

	parts := strings.Fields(string(packet))
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "HELLO":
		// HELLO <código> <nome>  ou  HELLO TOKEN <token> <nome>
		s.mu.Lock()
		pairToken := s.pairToken
		s.mu.Unlock()
		byToken := len(parts) >= 3 && parts[1] == "TOKEN"
		ok := false
		nameParts := parts[2:]
		if byToken {
			ok = pairToken != "" && parts[2] == pairToken
			nameParts = parts[3:]
		} else if len(parts) >= 2 {
			ok = parts[1] == s.token
		}
		if !ok {
			_, _ = conn.WriteTo([]byte("ERRO codigo"), addr)
			fmt.Println("[app] tentativa com código/token errado de", addr)
			return
		}
		_ = nameParts
		var b [4]byte
		_, _ = rand.Read(b[:])
		session := binary.BigEndian.Uint32(b[:])
		if session == 0 {
			session = 1
		}
		s.udpSession.Store(session)
		s.mu.Lock()
		s.seqInit = false
		s.clientIP = addrIP(addr)
		s.source = "app"
		s.lastSeen = time.Now()
		s.mu.Unlock()
		name := "celular"
		if len(nameParts) > 0 {
			name = strings.Join(nameParts, " ")
		}
		fmt.Printf("[app] %s conectado (%s)\n", name, addrIP(addr))
		s.addLog(name + " conectado (" + addrIP(addr) + ")")
		_, _ = conn.WriteTo([]byte(fmt.Sprintf("OK %d %s", session, pairToken)), addr)
	case "PING":
		if len(parts) == 3 {
			if sess, err := strconv.ParseUint(parts[1], 10, 32); err == nil &&
				uint32(sess) == s.udpSession.Load() {
				s.touchApp(addr)
				_, _ = conn.WriteTo([]byte("PONG "+parts[2]), addr)
			}
		}
	case "BYE":
		if len(parts) == 2 {
			if sess, err := strconv.ParseUint(parts[1], 10, 32); err == nil &&
				uint32(sess) == s.udpSession.Load() {
				s.udpSession.Store(0)
				s.mu.Lock()
				if s.source == "app" {
					s.clientIP = ""
					s.source = ""
				}
				s.mu.Unlock()
				fmt.Println("[app] celular desconectou")
			}
		}
	}
}

func addrIP(addr net.Addr) string {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}

func (s *server) touchApp(addr net.Addr) {
	s.mu.Lock()
	s.clientIP = addrIP(addr)
	s.source = "app"
	s.lastSeen = time.Now()
	s.mu.Unlock()
}

// onUDPSeq entrega o áudio na ordem, contando perdas. Lacuna pequena
// (até 5 quadros) vira silêncio do mesmo tamanho para o relógio do
// microfone virtual não pular; lacuna grande é pausa de verdade.
var lastArrival time.Time
var lastStamp uint32

func (s *server) onUDPSeq(seq uint32, stamp uint32, payload []byte) {
	// Jitter: diferença entre o espaçamento de chegada e o do relógio
	// do celular, suavizada (EMA). Alimenta o buffer adaptativo.
	now := time.Now()
	if !lastArrival.IsZero() && stamp > lastStamp {
		arrivalGap := float64(now.Sub(lastArrival).Milliseconds())
		stampGap := float64(stamp - lastStamp)
		dev := math.Abs(arrivalGap - stampGap)
		prev := math.Float64frombits(s.jitterBits.Load())
		s.jitterBits.Store(math.Float64bits(prev*0.9 + dev*0.1))
	}
	lastArrival, lastStamp = now, stamp
	s.mu.Lock()
	if !s.seqInit {
		s.expectedSeq = seq
		s.seqInit = true
	}
	diff := int32(seq - s.expectedSeq)
	if diff < 0 {
		s.mu.Unlock()
		s.duplicates.Add(1)
		return
	}
	if diff > 0 {
		s.lost.Add(int64(diff))
		if diff <= 5 {
			// PLC: repete o último quadro com fade, em vez de silêncio —
			// esconde a perda sem picotar a voz.
			for i := int32(0); i < diff; i++ {
				s.ring.push(plcFrame(s.lastPCM, len(payload), i))
				s.samples.Add(int64(len(payload) / 2))
			}
		}
	}
	s.expectedSeq = seq + 1
	s.lastPCM = append(s.lastPCM[:0], payload...)
	s.mu.Unlock()
	s.onAudio(payload)
}

// plcFrame gera o quadro de preenchimento: último áudio com ganho
// decrescente (0.75, 0.56, 0.42...), ou silêncio se não há histórico.
func plcFrame(last []byte, size int, step int32) []byte {
	out := make([]byte, size)
	if len(last) == 0 {
		return out
	}
	gain := math.Pow(0.75, float64(step+1))
	for i := 0; i+1 < size && i+1 < len(last); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(last[i:]))) * gain
		binary.LittleEndian.PutUint16(out[i:], uint16(int16(v)))
	}
	return out
}

// ---------- Opus (modo econômico) ----------

var (
	opusMu      sync.Mutex
	opusDecoder *opus.Decoder
)

// decodeOpus converte um quadro Opus (20 ms, 48 kHz mono) em PCM16.
// Decodificador puro em Go (pion/opus), sem cgo.
func (s *server) decodeOpus(frame []byte) ([]byte, error) {
	opusMu.Lock()
	defer opusMu.Unlock()
	if opusDecoder == nil {
		d, err := opus.NewDecoderWithOutput(sampleRate, 1)
		if err != nil {
			return nil, err
		}
		opusDecoder = &d
	}
	out := make([]int16, 960) // 20 ms
	n, err := opusDecoder.DecodeToInt16(frame, out)
	if err != nil {
		return nil, err
	}
	if n <= 0 {
		n = 960
	}
	if n > len(out) {
		n = len(out)
	}
	pcm := make([]byte, n*2)
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(out[i]))
	}
	return pcm, nil
}
