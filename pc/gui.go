package main

// Informações que a janela do PC mostra. A implementação da janela
// (Win32 puro, sem cgo) fica em gui_windows.go; fora do Windows o
// programa roda no console.

type guiInfo struct {
	code       string
	mainURL    string
	urls       []string
	cableFound bool
	recordPath string
}
