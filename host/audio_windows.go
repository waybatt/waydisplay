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

// Capture system playback with the small native WASAPI helper, then let FFmpeg
// encode the raw 48 kHz stereo float stream as low-latency Opus RTP.
func startAudioCapture(ffmpegPath string, track *webrtc.TrackLocalStaticRTP) (*exec.Cmd, *exec.Cmd, *net.UDPConn, error) {
	exe, err := os.Executable()
	if err != nil { return nil, nil, nil, err }
	capturePath := filepath.Join(filepath.Dir(exe), "audio_capture.exe")
	if _, err := os.Stat(capturePath); err != nil { return nil, nil, nil, fmt.Errorf("audio_capture.exe bulunamadi") }
	path, err := exec.LookPath(ffmpegPath)
	if err != nil {
		bundled := filepath.Join(filepath.Dir(exe), "ffmpeg.exe")
		if _, statErr := os.Stat(bundled); statErr == nil { path = bundled; err = nil }
	}
	if err != nil { return nil, nil, nil, fmt.Errorf("FFmpeg bulunamadi") }

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP:net.ParseIP("127.0.0.1"), Port:0})
	if err != nil { return nil, nil, nil, err }
	port := conn.LocalAddr().(*net.UDPAddr).Port
	capture := exec.Command(capturePath)
	capture.Stderr = os.Stderr
	captureOut, err := capture.StdoutPipe()
	if err != nil { conn.Close(); return nil, nil, nil, err }
	if err := capture.Start(); err != nil { conn.Close(); return nil, nil, nil, fmt.Errorf("WASAPI yakalama baslatilamadi: %w", err) }

	ffmpeg := exec.Command(path,
		"-hide_banner", "-loglevel", "warning",
		"-f", "f32le", "-ar", "48000", "-ac", "2", "-i", "pipe:0",
		"-vn", "-c:a", "libopus", "-b:a", "64k", "-application", "lowdelay", "-frame_duration", "20",
		"-payload_type", "111", "-f", "rtp", fmt.Sprintf("rtp://127.0.0.1:%d", port))
	ffmpeg.Stdin = captureOut
	ffmpeg.Stdout = os.Stdout
	ffmpeg.Stderr = os.Stderr
	if err := ffmpeg.Start(); err != nil {
		_ = capture.Process.Kill(); _ = capture.Wait(); conn.Close()
		return nil, nil, nil, fmt.Errorf("Opus kodlayici baslatilamadi: %w", err)
	}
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
	return ffmpeg, capture, conn, nil
}
