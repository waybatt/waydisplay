//go:build !windows

package main

import "errors"

func sendMouseMove(x, y int32) error {
	return errors.New("remote input is supported only by the Windows host")
}

func handleRemoteKey(action, key string) error {
  return errors.New("remote keyboard is supported only by the Windows host")
}
