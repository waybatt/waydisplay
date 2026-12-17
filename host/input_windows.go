//go:build windows

package main

import "syscall"

var user32 = syscall.NewLazyDLL("user32.dll")

// sendMouseMove is intentionally not exposed to signaling yet. Before enabling remote
// input, add explicit viewer consent, coordinate clamping, and an allow-listed event model.
func sendMouseMove(x, y int32) error {
	proc := user32.NewProc("SetCursorPos")
	result, _, callErr := proc.Call(uintptr(x), uintptr(y))
	if result == 0 { return callErr }
	return nil
}
