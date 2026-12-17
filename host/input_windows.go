//go:build windows

package main

import (
  "fmt"
  "syscall"
)

var user32 = syscall.NewLazyDLL("user32.dll")
const (
  smCXScreen = 0
  smCYScreen = 1
  mouseeventfLeftDown = 0x0002
  mouseeventfLeftUp = 0x0004
  mouseeventfRightDown = 0x0008
  mouseeventfRightUp = 0x0010
)

func handleRemoteInput(action string, nx, ny float64) error {
  if nx < 0 { nx = 0 }; if nx > 1 { nx = 1 }
  if ny < 0 { ny = 0 }; if ny > 1 { ny = 1 }
  width, _, _ := user32.NewProc("GetSystemMetrics").Call(smCXScreen)
  height, _, _ := user32.NewProc("GetSystemMetrics").Call(smCYScreen)
  if width == 0 || height == 0 { return fmt.Errorf("screen dimensions unavailable") }
  x := int32(nx * float64(width-1)); y := int32(ny * float64(height-1))
  switch action {
  case "move":
    return sendMouseMove(x,y)
  case "click":
    if err := sendMouseMove(x,y); err != nil { return err }
    mouseEvent(mouseeventfLeftDown); mouseEvent(mouseeventfLeftUp)
  case "right_click":
    if err := sendMouseMove(x,y); err != nil { return err }
    mouseEvent(mouseeventfRightDown); mouseEvent(mouseeventfRightUp)
  default:
    return fmt.Errorf("unsupported input action: %s", action)
  }
  return nil
}

func sendMouseMove(x, y int32) error {
  proc := user32.NewProc("SetCursorPos")
  result, _, callErr := proc.Call(uintptr(x), uintptr(y))
  if result == 0 { return callErr }
  return nil
}

func mouseEvent(flags uintptr) {
  user32.NewProc("mouse_event").Call(flags, 0, 0, 0, 0)
}
