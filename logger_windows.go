//go:build windows

package main

import (
	"log"
	"strings"
	"syscall"
	"unsafe"
)

var outputDebugString = syscall.NewLazyDLL("kernel32.dll").NewProc("OutputDebugStringW")

type debugStringWriter struct{}

func (debugStringWriter) Write(p []byte) (int, error) {
	message := strings.ReplaceAll(string(p), "\x00", "\uFFFD")
	wideMessage, err := syscall.UTF16FromString(message)
	if err != nil {
		return 0, err
	}

	outputDebugString.Call(uintptr(unsafe.Pointer(&wideMessage[0])))
	return len(p), nil
}

func configureLogging() {
	log.SetOutput(debugStringWriter{})
}
