package main

// Processamento leve no PC, aplicado a cada bloco de 20 ms antes de
// injetar no microfone virtual:
//   - passa-alta de 80 Hz: corta ronco de mesa, vento e batida no celular
//   - limiter suave: ganho alto no celular não vira distorção estourada
// E um gravador WAV opcional (-gravar arquivo.wav) com a linha do tempo
// contínua (inclui silêncio), útil para conferir qualidade e sincronizar.

import (
	"encoding/binary"
	"math"
	"os"
	"sync"
)

type dsp struct {
	enabled bool
	xPrev   float64
	yPrev   float64
	alpha   float64
}

func newDSP(enabled bool) *dsp {
	const fc = 80.0
	rc := 1.0 / (2 * math.Pi * fc)
	dt := 1.0 / sampleRate
	return &dsp{enabled: enabled, alpha: rc / (rc + dt)}
}

// process devolve um bloco novo (não altera o original, que pode ser o
// bloco de silêncio compartilhado).
func (d *dsp) process(pcm []byte) []byte {
	if !d.enabled {
		return pcm
	}
	out := make([]byte, len(pcm))
	for i := 0; i+1 < len(pcm); i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(pcm[i:]))) / 32768.0
		y := d.alpha * (d.yPrev + x - d.xPrev)
		d.xPrev = x
		d.yPrev = y
		// Limiter suave acima de 0.9.
		if y > 0.9 {
			y = 0.9 + 0.1*math.Tanh((y-0.9)/0.1)
		} else if y < -0.9 {
			y = -0.9 - 0.1*math.Tanh((-y-0.9)/0.1)
		}
		v := int16(math.Max(-32768, math.Min(32767, math.Round(y*32767))))
		binary.LittleEndian.PutUint16(out[i:], uint16(v))
	}
	return out
}

// ---------- gravador WAV ----------

type wavRecorder struct {
	mu        sync.Mutex
	f         *os.File
	dataBytes int64
}

func newWAVRecorder(path string) (*wavRecorder, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	r := &wavRecorder{f: f}
	// Cabeçalho provisório; os tamanhos são corrigidos no Close.
	_, err = f.Write(wavHeader(0))
	if err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}

func wavHeader(dataBytes int64) []byte {
	h := make([]byte, 44)
	copy(h[0:4], "RIFF")
	binary.LittleEndian.PutUint32(h[4:8], uint32(36+dataBytes))
	copy(h[8:12], "WAVE")
	copy(h[12:16], "fmt ")
	binary.LittleEndian.PutUint32(h[16:20], 16)
	binary.LittleEndian.PutUint16(h[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(h[22:24], 1) // mono
	binary.LittleEndian.PutUint32(h[24:28], sampleRate)
	binary.LittleEndian.PutUint32(h[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(h[32:34], 2)
	binary.LittleEndian.PutUint16(h[34:36], 16)
	copy(h[36:40], "data")
	binary.LittleEndian.PutUint32(h[40:44], uint32(dataBytes))
	return h
}

func (r *wavRecorder) Write(pcm []byte) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n, _ := r.f.Write(pcm)
	r.dataBytes += int64(n)
}

func (r *wavRecorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = r.f.Seek(0, 0)
	_, _ = r.f.Write(wavHeader(r.dataBytes))
	_ = r.f.Close()
}
