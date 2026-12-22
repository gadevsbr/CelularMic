//go:build windows

package main

// Saída de áudio no Windows via winmm (waveOut), sem cgo: o binário é
// um .exe único, sem DLLs extras. Toca PCM16 mono 48 kHz no dispositivo
// escolhido (CABLE Input do VB-CABLE, ou alto-falantes no modo teste).

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

type Sink interface {
	Write(pcm []byte) error
	Name() string
	Close()
}

var (
	winmm                  = syscall.NewLazyDLL("winmm.dll")
	procWaveOutGetNumDevs  = winmm.NewProc("waveOutGetNumDevs")
	procWaveOutGetDevCapsW = winmm.NewProc("waveOutGetDevCapsW")
	procWaveOutOpen        = winmm.NewProc("waveOutOpen")
	procWaveOutPrepare     = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutUnprepare   = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutWrite       = winmm.NewProc("waveOutWrite")
	procWaveOutReset       = winmm.NewProc("waveOutReset")
	procWaveOutClose       = winmm.NewProc("waveOutClose")
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleOutputCP = kernel32.NewProc("SetConsoleOutputCP")
)

func initConsole() {
	_, _, _ = procSetConsoleOutputCP.Call(65001) // UTF-8 no console
}

type waveOutCaps struct {
	wMid           uint16
	wPid           uint16
	vDriverVersion uint32
	szPname        [32]uint16
	dwFormats      uint32
	wChannels      uint16
	wReserved1     uint16
	dwSupport      uint32
}

func listOutputDevices() []string {
	n, _, _ := procWaveOutGetNumDevs.Call()
	var names []string
	for i := uintptr(0); i < n; i++ {
		var caps waveOutCaps
		r, _, _ := procWaveOutGetDevCapsW.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			continue
		}
		names = append(names, syscall.UTF16ToString(caps.szPname[:]))
	}
	return names
}

func findCable(devices []string) string {
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d), "cable input") {
			return d
		}
	}
	return ""
}

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

const whdrDone = 0x00000001

type queuedBuffer struct {
	hdr  waveHdr
	data []byte
}

type waveSink struct {
	mu      sync.Mutex
	handle  uintptr
	name    string
	buffers []*queuedBuffer
}

func (s *waveSink) Name() string { return s.name }

func (s *waveSink) Write(pcm []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Recolhe buffers já tocados.
	alive := s.buffers[:0]
	for _, b := range s.buffers {
		if b.hdr.dwFlags&whdrDone != 0 {
			_, _, _ = procWaveOutUnprepare.Call(s.handle, uintptr(unsafe.Pointer(&b.hdr)), unsafe.Sizeof(b.hdr))
		} else {
			alive = append(alive, b)
		}
	}
	s.buffers = alive
	if len(s.buffers) > 25 { // 500 ms enfileirados: algo travou, descarta
		return nil
	}
	data := make([]byte, len(pcm))
	copy(data, pcm)
	b := &queuedBuffer{data: data}
	b.hdr.lpData = uintptr(unsafe.Pointer(&b.data[0]))
	b.hdr.dwBufferLength = uint32(len(data))
	r, _, _ := procWaveOutPrepare.Call(s.handle, uintptr(unsafe.Pointer(&b.hdr)), unsafe.Sizeof(b.hdr))
	if r != 0 {
		return fmt.Errorf("waveOutPrepareHeader falhou (%d)", r)
	}
	r, _, _ = procWaveOutWrite.Call(s.handle, uintptr(unsafe.Pointer(&b.hdr)), unsafe.Sizeof(b.hdr))
	if r != 0 {
		_, _, _ = procWaveOutUnprepare.Call(s.handle, uintptr(unsafe.Pointer(&b.hdr)), unsafe.Sizeof(b.hdr))
		return fmt.Errorf("waveOutWrite falhou (%d)", r)
	}
	s.buffers = append(s.buffers, b)
	return nil
}

func (s *waveSink) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, _ = procWaveOutReset.Call(s.handle)
	for _, b := range s.buffers {
		_, _, _ = procWaveOutUnprepare.Call(s.handle, uintptr(unsafe.Pointer(&b.hdr)), unsafe.Sizeof(b.hdr))
	}
	s.buffers = nil
	_, _, _ = procWaveOutClose.Call(s.handle)
}

func openSink(monitor bool) (Sink, error) {
	devices := listOutputDevices()
	deviceID := uintptr(0xFFFFFFFF) // WAVE_MAPPER: dispositivo padrão
	name := "Alto-falantes (modo teste/monitor)"
	if !monitor {
		for i, d := range devices {
			if strings.Contains(strings.ToLower(d), "cable input") {
				deviceID = uintptr(i)
				name = d + " -> microfone virtual \"CABLE Output\""
				break
			}
		}
	}
	format := waveFormatEx{
		wFormatTag:      1, // PCM
		nChannels:       1,
		nSamplesPerSec:  sampleRate,
		nAvgBytesPerSec: sampleRate * 2,
		nBlockAlign:     2,
		wBitsPerSample:  16,
	}
	var handle uintptr
	r, _, _ := procWaveOutOpen.Call(
		uintptr(unsafe.Pointer(&handle)),
		deviceID,
		uintptr(unsafe.Pointer(&format)),
		0, 0, 0, // sem callback
	)
	if r != 0 {
		return nil, fmt.Errorf("waveOutOpen falhou (%d) no dispositivo %q", r, name)
	}
	return &waveSink{handle: handle, name: name}, nil
}
