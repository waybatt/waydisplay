//go:build !windows

package main

import (
	"fmt"
	"net"
	"os/exec"

	"github.com/pion/webrtc/v4"
)

func startAudioCapture(string, *webrtc.TrackLocalStaticRTP) (*exec.Cmd, *net.UDPConn, error) {
	return nil, nil, fmt.Errorf("WASAPI audio capture is supported only on Windows")
}
