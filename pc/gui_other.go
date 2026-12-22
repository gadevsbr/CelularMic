//go:build !windows

package main

import "fmt"

// Fora do Windows não há janela: roda no console.
func runGUI(s *server, info guiInfo) bool { return false }

func showError(title, msg string) {
	fmt.Println(title + ": " + msg)
}
