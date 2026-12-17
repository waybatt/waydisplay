//go:build windows

package main

import (
  "fmt"
  "syscall"\n  "unsafe"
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
  if action == "move_relative" {
    var cursor struct { X int32; Y int32 }
    result, _, callErr := user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&cursor)))
    if result == 0 { return callErr }
    return sendMouseMove(cursor.X+int32(nx), cursor.Y+int32(ny))
  }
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
    mouseEvent(mouseeventfLeftDown); mouseEvent(mouseeventfLeftUp)
  case "right_click":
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

const keyeventfKeyup = 0x0002
func handleRemoteKey(action, key string) error {
  keys := map[string]byte{
    "ESC": 0x1B, "TAB": 0x09, "Q": 0x51, "E": 0x45, "R": 0x52, "F": 0x46, "G": 0x47,
    "W": 0x57, "A": 0x41, "S": 0x53, "D": 0x44, "SHIFT": 0x10, "CTRL": 0x11,
    "SPACE": 0x20, "ENTER": 0x0D, "BACKSPACE": 0x08,
  }
  vk, ok := keys[key]
  if !ok { return fmt.Errorf("unsupported key: %s", key) }
  var flags uintptr
  if action == "key_up" { flags = keyeventfKeyup } else if action != "key_down" { return fmt.Errorf("unsupported key action: %s", action) }
  user32.NewProc("keybd_event").Call(uintptr(vk), 0, flags, 0)
  return nil
}
