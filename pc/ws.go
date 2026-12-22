package main

// Servidor WebSocket mínimo (RFC 6455), só o necessário para receber o
// áudio binário do celular: handshake, frames binários/texto, ping/pong
// e fechamento. Sem dependências externas.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

func (s *server) handleWS(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("t") != s.token {
		http.Error(w, "código inválido", http.StatusForbidden)
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "esperado websocket", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "sem suporte a hijack", http.StatusInternalServerError)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}

	h := sha1.New()
	h.Write([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(h.Sum(nil))
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\n"+
		"Upgrade: websocket\r\n"+
		"Connection: Upgrade\r\n"+
		"Sec-WebSocket-Accept: %s\r\n\r\n", accept)
	rw.Flush()

	// Um celular por vez: conexão nova substitui a antiga (reconexão).
	s.mu.Lock()
	if s.client != nil {
		s.client.Close()
	}
	s.client = conn
	s.clientIP = clientIP(r)
	s.source = "web"
	s.lastSeen = time.Now()
	s.mu.Unlock()
	fmt.Println("[web] celular conectado:", s.clientIP)

	defer func() {
		s.mu.Lock()
		if s.client == conn {
			s.client = nil
			if s.source == "web" {
				s.clientIP = ""
				s.source = ""
			}
		}
		s.mu.Unlock()
		conn.Close()
		fmt.Println("[conexão] celular desconectou")
	}()

	br := rw.Reader
	for {
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		op, payload, err := readFrame(br)
		if err != nil {
			return
		}
		switch op {
		case 0x2: // binário: PCM16
			s.onAudio(payload)
		case 0x1: // texto: mensagens de controle (hoje só registro)
			// ignorado de propósito; ganho/mudo são aplicados no celular
		case 0x9: // ping -> pong
			_ = writeFrame(conn, 0xA, payload)
		case 0x8: // close
			_ = writeFrame(conn, 0x8, nil)
			return
		}
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func readFrame(br *bufio.Reader) (byte, []byte, error) {
	var payload []byte
	var opcode byte
	for {
		hdr := make([]byte, 2)
		if _, err := io.ReadFull(br, hdr); err != nil {
			return 0, nil, err
		}
		fin := hdr[0]&0x80 != 0
		op := hdr[0] & 0x0F
		masked := hdr[1]&0x80 != 0
		length := uint64(hdr[1] & 0x7F)
		switch length {
		case 126:
			b := make([]byte, 2)
			if _, err := io.ReadFull(br, b); err != nil {
				return 0, nil, err
			}
			length = uint64(binary.BigEndian.Uint16(b))
		case 127:
			b := make([]byte, 8)
			if _, err := io.ReadFull(br, b); err != nil {
				return 0, nil, err
			}
			length = binary.BigEndian.Uint64(b)
		}
		if length > 1<<20 {
			return 0, nil, fmt.Errorf("frame grande demais: %d", length)
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(br, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(br, data); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}
		// Frames de controle não são fragmentados.
		if op >= 0x8 {
			return op, data, nil
		}
		if op != 0 {
			opcode = op
		}
		payload = append(payload, data...)
		if fin {
			return opcode, payload, nil
		}
	}
}

func writeFrame(conn net.Conn, op byte, payload []byte) error {
	var hdr []byte
	switch {
	case len(payload) < 126:
		hdr = []byte{0x80 | op, byte(len(payload))}
	case len(payload) < 65536:
		hdr = []byte{0x80 | op, 126, byte(len(payload) >> 8), byte(len(payload))}
	default:
		hdr = make([]byte, 10)
		hdr[0] = 0x80 | op
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:], uint64(len(payload)))
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(hdr); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := conn.Write(payload)
		return err
	}
	return nil
}
