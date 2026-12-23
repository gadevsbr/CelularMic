package main

// Processamento leve no PC, aplicado a cada bloco de 20 ms antes de
// injetar no microfone virtual:
//   - passa-alta de 90 Hz: corta ronco de mesa, vento e batida no celular
//   - EQ de presença (+3,5 dB em 4 kHz): voz mais clara e inteligível
//   - compressor (limiar -20 dB, razão 3:1, makeup +6 dB): segura os
//     picos e levanta a voz, sem o "baixo mas clipando" da v1.2
//   - AGC lento mirando RMS de -21 dB: nível consistente mesmo variando
//     a distância do celular
//   - limiter suave com teto em -1 dB: nunca estoura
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
	// biquad de presença
	b0, b1, b2, a1, a2 float64
	px1, px2, py1, py2 float64
	// compressor + AGC
	env     float64 // envelope do compressor (linear)
	agcGain float64 // ganho lento do AGC
}

func newDSP(enabled bool) *dsp {
	const fc = 90.0
	rc := 1.0 / (2 * math.Pi * fc)
	dt := 1.0 / sampleRate
	d := &dsp{enabled: enabled, alpha: rc / (rc + dt), agcGain: 1}
	// Peaking RBJ: f0=4 kHz, Q=0,9, +3,5 dB.
	const f0, q, gainDB = 4000.0, 0.9, 3.5
	a := math.Pow(10, gainDB/40)
	w := 2 * math.Pi * f0 / sampleRate
	alpha := math.Sin(w) / (2 * q)
	cosw := math.Cos(w)
	b0 := 1 + alpha*a
	b1 := -2 * cosw
	b2 := 1 - alpha*a
	a0 := 1 + alpha/a
	d.b0, d.b1, d.b2 = b0/a0, b1/a0, b2/a0
	d.a1, d.a2 = -2*cosw/a0, (1-alpha/a)/a0
	return d
}

// process devolve um bloco novo (não altera o original, que pode ser o
// bloco de silêncio compartilhado).
func (d *dsp) process(pcm []byte) []byte {
	if !d.enabled {
		return pcm
	}
	out := make([]byte, len(pcm))
	// AGC lento: mede o RMS do bloco e aproxima o ganho do alvo
	// (-21 dB) só quando há voz; silêncio não levanta o ruído.
	var sum float64
	n := len(pcm) / 2
	for i := 0; i+1 < len(pcm); i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(pcm[i:]))) / 32768.0
		sum += x * x
	}
	if n > 0 {
		rms := math.Sqrt(sum / float64(n))
		if rms > 0.005 { // acima de ~-46 dB: tem voz
			target := 0.089 / rms // -21 dBFS
			if target > 3 {
				target = 3
			} else if target < 0.5 {
				target = 0.5
			}
			d.agcGain += (target - d.agcGain) * 0.02
		}
	}
	const (
		attack  = 0.0042  // ~5 ms
		release = 0.00017 // ~120 ms
		thresh  = 0.1     // -20 dBFS
		ratio   = 3.0
		makeup  = 2.0 // +6 dB
		ceiling = 0.89
	)
	for i := 0; i+1 < len(pcm); i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(pcm[i:]))) / 32768.0
		// Passa-alta.
		y := d.alpha * (d.yPrev + x - d.xPrev)
		d.xPrev = x
		d.yPrev = y
		// Presença (biquad).
		z := d.b0*y + d.b1*d.px1 + d.b2*d.px2 - d.a1*d.py1 - d.a2*d.py2
		d.px2, d.px1 = d.px1, y
		d.py2, d.py1 = d.py1, z
		y = z * d.agcGain
		// Compressor com envelope ataque/release.
		abs := math.Abs(y)
		if abs > d.env {
			d.env += (abs - d.env) * attack
		} else {
			d.env += (abs - d.env) * release
		}
		gain := makeup
		if d.env > thresh {
			over := 20 * math.Log10(d.env/thresh)
			gain = makeup * math.Pow(10, -(over-over/ratio)/20)
		}
		y *= gain
		// Limiter suave, teto em -1 dB.
		if y > ceiling {
			y = ceiling + (1-ceiling)*math.Tanh((y-ceiling)/(1-ceiling))
		} else if y < -ceiling {
			y = -ceiling - (1-ceiling)*math.Tanh((-y-ceiling)/(1-ceiling))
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
