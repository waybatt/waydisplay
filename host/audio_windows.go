//go:build windows

package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// WASAPI loopback captures the Windows default playback device. FFmpeg encodes
// Opus and sends RTP to a private localhost UDP socket; Pion forwards those
// packets on the negotiated WebRTC audio track.
func startAudioCapture(ffmpegPath string, track *webrtc.TrackLocalStaticRTP) (*exec.Cmd, *net.UDPConn, error) {
	path, err := exec.LookPath(ffmpegPath)
	if err != nil {
		if exe, exeErr := os.Executable(); exeErr == nil {
			bundled := filepath.Join(filepath.Dir(exe), "ffmpeg.exe")
			if _, statErr := os.Stat(bundled); statErr == nil { path = bundled; err = nil }
		}
	}
	if err != nil { return nil, nil, fmt.Errorf("FFmpeg bulunamadi") }
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP:net.ParseIP("127.0.0.1"), Port:0})
	if err != nil { return nil, nil, err }
	port := conn.LocalAddr().(*net.UDPAddr).Port
	cmd := exec.Command(path,
		"-hide_banner", "-loglevel", "warning",
		"-f", "wasapi", "-loopback", "1", "-i", "default",
		"-vn", "-ac", "2", "-ar", "48000",
		"-c:a", "libopus", "-b:a", "64k", "-application", "lowdelay", "-frame_duration", "20",
		"-payload_type", "111", "-f", "rtp", fmt.Sprintf("rtp://127.0.0.1:%d", port))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { conn.Close(); return nil, nil, fmt.Errorf("WASAPI loopback baslatilamadi: %w", err) }
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, readErr := conn.ReadFromUDP(buf)
			if readErr != nil { return }
			packet := &rtp.Packet{}
			if packet.Unmarshal(buf[:n]) != nil { continue }
			if writeErr := track.WriteRTP(packet); writeErr != nil { return }
		}
	}()
	return cmd, conn, nil
}
