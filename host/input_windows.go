//go:build windows

package main

import (
  "fmt"
  "syscall"
  "unsafe"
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
    "ESC": 0x1B, "TAB": 0x09, "CAPSLOCK": 0x14, "BACKSPACE": 0x08, "ENTER": 0x0D,
    "SHIFT": 0x10, "CTRL": 0x11, "ALT": 0x12, "SPACE": 0x20,
    "ARROWLEFT": 0x25, "ARROWUP": 0x26, "ARROWRIGHT": 0x27, "ARROWDOWN": 0x28,
    "0": 0x30, "1": 0x31, "2": 0x32, "3": 0x33, "4": 0x34,
    "5": 0x35, "6": 0x36, "7": 0x37, "8": 0x38, "9": 0x39,
    "A": 0x41, "B": 0x42, "C": 0x43, "D": 0x44, "E": 0x45, "F": 0x46,
    "G": 0x47, "H": 0x48, "I": 0x49, "J": 0x4A, "K": 0x4B, "L": 0x4C,
    "M": 0x4D, "N": 0x4E, "O": 0x4F, "P": 0x50, "Q": 0x51, "R": 0x52,
    "S": 0x53, "T": 0x54, "U": 0x55, "V": 0x56, "W": 0x57, "X": 0x58,
    "Y": 0x59, "Z": 0x5A,
  }
  vk, ok := keys[key]
  if !ok { return fmt.Errorf("unsupported key: %s", key) }
  var flags uintptr
  if action == "key_up" { flags = keyeventfKeyup } else if action != "key_down" { return fmt.Errorf("unsupported key action: %s", action) }
  user32.NewProc("keybd_event").Call(uintptr(vk), 0, flags, 0)
  return nil
}
