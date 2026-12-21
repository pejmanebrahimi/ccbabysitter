package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// isTerminal reports whether f is a console: only a console has a console
// mode. The NUL device is a character device too, so its file type cannot
// tell.
func isTerminal(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}

// withEscapes runs draw with f, a console, acting on colour escapes, and
// puts its mode back after. A console that cannot act on them, and would
// print them as text, never runs draw.
func withEscapes(f *os.File, draw func()) {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING == 0 {
		if windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
			return
		}
		defer func() { _ = windows.SetConsoleMode(h, mode) }()
	}
	draw()
}
