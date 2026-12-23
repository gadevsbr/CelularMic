package main

import (
	"encoding/binary"
	"fmt"
	"github.com/pion/opus"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakePacketConn struct{ writes [][]byte }

func (f *fakePacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	return 0, nil, fmt.Errorf("sem leitura")
}
func (f *fakePacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	cp := make([]byte, len(p))
	copy(cp, p)
	f.writes = append(f.writes, cp)
	return len(p), nil
}
func (f *fakePacketConn) Close() error                       { return nil }
func (f *fakePacketConn) LocalAddr() net.Addr                { return &net.UDPAddr{} }
func (f *fakePacketConn) SetDeadline(t time.Time) error      { return nil }
func (f *fakePacketConn) SetReadDeadline(t time.Time) error  { return nil }
func (f *fakePacketConn) SetWriteDeadline(t time.Time) error { return nil }

// Fluxo completo do app Android simulado sem rede: código errado,
// pareamento, áudio com perda, ping/pong e bye.
func TestFluxoAppUDP(t *testing.T) {
	s := &server{token: "123456", ring: &ring{}, dsp: newDSP(true)}
	conn := &fakePacketConn{}
	addr := &net.UDPAddr{IP: net.ParseIP("192.168.0.50"), Port: 50000}

	s.handleUDPPacket(conn, addr, []byte("HELLO 000000 Teste"))
	if string(conn.writes[0]) != "ERRO codigo" {
		t.Fatalf("código errado devia recusar, veio %q", conn.writes[0])
	}

	s.handleUDPPacket(conn, addr, []byte("HELLO 123456 Galaxy Teste"))
	reply := string(conn.writes[1])
	if !strings.HasPrefix(reply, "OK ") {
		t.Fatalf("pareamento falhou: %q", reply)
	}
	var session uint32
	fmt.Sscanf(reply, "OK %d", &session)
	if session == 0 || s.source != "app" {
		t.Fatalf("sessão/fonte erradas: %d %q", session, s.source)
	}

	frame := pcm(make([]int16, 480)...)
	for seq := uint32(0); seq < 100; seq++ {
		if seq == 50 || seq == 51 {
			continue // perda simulada
		}
		packet := make([]byte, 16+len(frame))
		packet[0], packet[1], packet[2] = 'C', 'M', 2
		binary.BigEndian.PutUint32(packet[4:8], session)
		binary.BigEndian.PutUint32(packet[8:12], seq)
		copy(packet[16:], frame)
		s.handleUDPPacket(conn, addr, packet)
	}
	if s.packets.Load() != 98 || s.lost.Load() != 2 {
		t.Fatalf("pacotes=%d perdidos=%d, esperado 98/2", s.packets.Load(), s.lost.Load())
	}

	// Sessão errada não entra.
	packet := make([]byte, 16+len(frame))
	packet[0], packet[1], packet[2] = 'C', 'M', 2
	binary.BigEndian.PutUint32(packet[4:8], session+999)
	copy(packet[16:], frame)
	s.handleUDPPacket(conn, addr, packet)
	if s.packets.Load() != 98 {
		t.Fatal("pacote de outra sessão foi aceito")
	}

	s.handleUDPPacket(conn, addr, []byte(fmt.Sprintf("PING %d 4242", session)))
	if string(conn.writes[len(conn.writes)-1]) != "PONG 4242" {
		t.Fatalf("pong errado: %q", conn.writes[len(conn.writes)-1])
	}

	s.handleUDPPacket(conn, addr, []byte(fmt.Sprintf("BYE %d", session)))
	if s.udpSession.Load() != 0 || s.clientIP != "" {
		t.Fatal("bye não limpou a sessão")
	}
}

func pcm(samples ...int16) []byte {
	b := make([]byte, len(samples)*2)
	for i, v := range samples {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(v))
	}
	return b
}

func TestPassaAltaRemoveDC(t *testing.T) {
	d := newDSP(true)
	// Sinal constante (DC) tem que sumir depois de um tempo.
	var last []byte
	for i := 0; i < 50; i++ {
		samples := make([]int16, chunkSamples)
		for j := range samples {
			samples[j] = 10000
		}
		last = d.process(pcm(samples...))
	}
	v := int16(binary.LittleEndian.Uint16(last[len(last)-2:]))
	if math.Abs(float64(v)) > 200 {
		t.Fatalf("DC não foi removido: último valor %d", v)
	}
}

func TestLimiterNaoEstoura(t *testing.T) {
	d := newDSP(true)
	samples := make([]int16, chunkSamples)
	for i := range samples {
		if i%2 == 0 {
			samples[i] = 32767
		} else {
			samples[i] = -32768
		}
	}
	out := d.process(pcm(samples...))
	for i := 0; i < len(out); i += 2 {
		v := int16(binary.LittleEndian.Uint16(out[i:]))
		if v > 32767 || v < -32768 {
			t.Fatalf("valor fora da faixa: %d", v)
		}
	}
}

func TestSeqComLacunaPreencheEContaPerda(t *testing.T) {
	s := &server{ring: &ring{}, dsp: newDSP(true)}
	frame := pcm(make([]int16, 480)...)
	s.onUDPSeq(10, 1000, frame)
	s.onUDPSeq(13, 1030, frame) // perdeu 11 e 12
	if s.lost.Load() != 2 {
		t.Fatalf("perdidos = %d, esperado 2", s.lost.Load())
	}
	// 1 quadro + 2 de silêncio + 1 quadro = 4 * 960 bytes
	if s.ring.len() != 4*len(frame) {
		t.Fatalf("ring = %d bytes, esperado %d", s.ring.len(), 4*len(frame))
	}
	s.onUDPSeq(12, 1020, frame) // atrasado/duplicado: descarta
	if s.duplicates.Load() != 1 {
		t.Fatalf("duplicados = %d, esperado 1", s.duplicates.Load())
	}
}

func TestGravadorWAV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "teste.wav")
	rec, err := newWAVRecorder(path)
	if err != nil {
		t.Fatal(err)
	}
	rec.Write(pcm(make([]int16, 48000)...)) // 1 segundo
	rec.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 44+96000 {
		t.Fatalf("tamanho = %d, esperado %d", info.Size(), 44+96000)
	}
	raw, _ := os.ReadFile(path)
	if string(raw[0:4]) != "RIFF" || binary.LittleEndian.Uint32(raw[40:44]) != 96000 {
		t.Fatal("cabeçalho WAV incorreto")
	}
}

func TestPLCRepeteUltimoQuadroComFade(t *testing.T) {
	last := pcm(10000, -10000, 5000)
	out := plcFrame(last, len(last), 0)
	v := int16(binary.LittleEndian.Uint16(out[0:]))
	if v != 7500 {
		t.Fatalf("PLC 1o passo = %d, esperado 7500 (fade 0.75)", v)
	}
	out2 := plcFrame(last, len(last), 1)
	v2 := int16(binary.LittleEndian.Uint16(out2[0:]))
	if v2 >= v || v2 <= 0 {
		t.Fatalf("PLC 2o passo = %d, esperado entre 1 e %d", v2, v)
	}
	if got := plcFrame(nil, 960, 0); len(got) != 960 {
		t.Fatalf("PLC sem histórico = %d bytes", len(got))
	}
}

func TestBufferAdaptativo(t *testing.T) {
	s := &server{}
	if got := s.adaptiveTarget(); got != 40*96 {
		t.Fatalf("sem jitter: %d bytes, esperado %d (40 ms)", got, 40*96)
	}
	s.jitterBits.Store(math.Float64bits(30))
	if got := s.adaptiveTarget(); got != 100*96 {
		t.Fatalf("jitter 30: %d bytes, esperado %d (100 ms)", got, 100*96)
	}
	s.jitterBits.Store(math.Float64bits(500))
	if got := s.adaptiveTarget(); got != 160*96 {
		t.Fatalf("jitter alto: %d bytes, esperado teto %d (160 ms)", got, 160*96)
	}
}

func TestOpusRoundTrip(t *testing.T) {
	enc, err := opus.NewEncoder(opus.WithSampleRate(48000), opus.WithChannels(1),
		opus.WithBitrate(32000))
	if err != nil {
		t.Skip("encoder opus indisponível:", err)
	}
	pcm := make([]byte, 960*2)
	for i := 0; i < 960; i++ {
		v := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/48000))
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
	}
	frame := make([]byte, 1500)
	n, err := enc.Encode(pcm, frame)
	if err != nil || n == 0 {
		t.Fatalf("encode opus: n=%d err=%v", n, err)
	}
	s := &server{}
	out, err := s.decodeOpus(frame[:n])
	if err != nil {
		t.Fatal("decode opus:", err)
	}
	if len(out) != 960*2 {
		t.Fatalf("PCM decodificado = %d bytes, esperado %d", len(out), 960*2)
	}
	var sum float64
	for i := 0; i+1 < len(out); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(out[i:]))) / 32768
		sum += v * v
	}
	if rms := math.Sqrt(sum / 960); rms < 0.05 {
		t.Fatalf("RMS decodificado muito baixo: %f", rms)
	}
}

// v1.3: compressor + AGC levantam voz baixa e seguram pico alto,
// sem passar do teto do limiter.
func TestCompressorEAGC(t *testing.T) {
	sine := func(amp float64) []byte {
		pcm := make([]byte, 960*2)
		for i := 0; i < 960; i++ {
			v := int16(amp * 32767 * math.Sin(2*math.Pi*440*float64(i)/sampleRate))
			binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
		}
		return pcm
	}
	rms := func(pcm []byte) float64 {
		var sum float64
		for i := 0; i+1 < len(pcm); i += 2 {
			x := float64(int16(binary.LittleEndian.Uint16(pcm[i:]))) / 32768
			sum += x * x
		}
		return math.Sqrt(sum / float64(len(pcm)/2))
	}
	// Voz baixa (RMS ~-37 dB) deve sair bem mais alta depois de ~2 s.
	d := newDSP(true)
	var out []byte
	for i := 0; i < 100; i++ {
		out = d.process(sine(0.02))
	}
	if got := rms(out); got < 0.05 {
		t.Fatalf("voz baixa não levantou: RMS %.3f", got)
	}
	// Sinal estourado não passa do teto.
	d2 := newDSP(true)
	for i := 0; i < 20; i++ {
		out = d2.process(sine(1.5))
	}
	for i := 0; i+1 < len(out); i += 2 {
		if v := math.Abs(float64(int16(binary.LittleEndian.Uint16(out[i:])))) / 32768; v > 0.995 {
			t.Fatalf("passou do teto: %.3f", v)
		}
	}
}
