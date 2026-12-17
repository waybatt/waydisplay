//go:build !windows

package main

import "fmt"

func initVirtualGamepad() error { return nil }
func updateVirtualGamepad(uint16, uint8, uint8, int16, int16, int16, int16) error {
	return fmt.Errorf("sanal kontrolcu yalnizca Windows Host uzerinde desteklenir")
}
