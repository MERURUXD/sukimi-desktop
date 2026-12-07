package main

import (
	s "github.com/egoist/mygo/style"
)

func (l *labState) controlsPage() {
	unported("lab_pages_controls.go:labState.controlsPage")
}

func pickAccentInk(dark bool) s.Color {
	if dark {
		return s.Hex("#111111")
	}
	return s.Hex("#ffffff")
}
