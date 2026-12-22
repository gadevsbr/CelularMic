//go:build !windows

package main

// Fora do Windows (testes de desenvolvimento): a saída só conta o que
// recebeu, sem tocar som. O produto final é o CelularMic.exe.

import "sync/atomic"

type Sink interface {
	Write(pcm []byte) error
	Name() string
	Close()
}

func initConsole() {}

func listOutputDevices() []string { return nil }

func findCable(devices []string) string { return "" }

type testSink struct{ bytes atomic.Int64 }

func (s *testSink) Write(pcm []byte) error { s.bytes.Add(int64(len(pcm))); return nil }
func (s *testSink) Name() string           { return "teste (sem áudio, fora do Windows)" }
func (s *testSink) Close()                 {}

func openSink(monitor bool) (Sink, error) { return &testSink{}, nil }
