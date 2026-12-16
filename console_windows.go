package main

import (
	"os"
	"syscall"
)

// attachParentConsole connects the output to the terminal webator was started
// from. Windows releases are GUI programs, which otherwise print nowhere.
// Output that is already redirected to a file or pipe is left alone.
func attachParentConsole() {
	const attachParentProcess = ^uintptr(0)
	if _, err := os.Stdout.Stat(); err == nil {
		return
	}
	attached, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole").Call(attachParentProcess)
	if attached == 0 {
		return
	}
	if console, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = console, console
	}
}
