//go:build !windows

package main

import (
	"fmt"
	"net"
	"os/exec"

	"github.com/pion/webrtc/v4"
)

func startAudioCapture(string, *webrtc.TrackLocalStaticRTP) (*exec.Cmd, *exec.Cmd, *net.UDPConn, error) {
	return nil, nil, nil, fmt.Errorf("system audio capture is supported only on Windows")
}
