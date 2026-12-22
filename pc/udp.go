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
	"net"
	"os"
	"strconv"
	"strings"
	"time"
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
		s.onUDPSeq(seq, packet[udpHeaderSize:])
		return
	}

	parts := strings.Fields(string(packet))
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "HELLO":
		if len(parts) < 2 || parts[1] != s.token {
			_, _ = conn.WriteTo([]byte("ERRO codigo"), addr)
			fmt.Println("[app] tentativa com código errado de", addr)
			return
		}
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
		if len(parts) > 2 {
			name = strings.Join(parts[2:], " ")
		}
		fmt.Printf("[app] %s conectado (%s)\n", name, addrIP(addr))
		_, _ = conn.WriteTo([]byte(fmt.Sprintf("OK %d", session)), addr)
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
func (s *server) onUDPSeq(seq uint32, payload []byte) {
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
			silence := make([]byte, int(diff)*len(payload))
			s.ring.push(silence)
			s.samples.Add(int64(len(silence) / 2))
		}
	}
	s.expectedSeq = seq + 1
	s.mu.Unlock()
	s.onAudio(payload)
}
