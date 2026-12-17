package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

type Config struct {
	WorkerURL      string `json:"worker_url"`
	RoomPINDisplay bool   `json:"room_pin_display"`
	FFmpegPath     string `json:"ffmpeg_path"`
	RoomID         string `json:"room_id"`
	PIN            string `json:"pin"`
	HostToken      string `json:"host_token"`
}

type Room struct {
	RoomID    string `json:"room_id"`
	PIN       string `json:"pin"`
	HostToken string `json:"host_token"`
}

func main() {
	configPath := flag.String("config", "config.json", "path to config file")
	flag.Parse()
	cfg, err := loadConfig(*configPath)
	if err != nil { log.Fatal(err) }
	room, err := createRoom(cfg)
	if err != nil { log.Fatalf("room creation failed: %v", err) }
	if err := initVirtualGamepad(); err != nil {
		log.Printf("Sanal Xbox kontrolcusu baslatilamadi: %v", err)
	} else {
		log.Println("Sanal Xbox 360 kontrolcusu hazir; tarayicidan DualSense bekleniyor.")
	}

	fmt.Println()
	fmt.Println("========================================")
	fmt.Println("             WAYDISPLAY HOST")
	fmt.Println("========================================")
	fmt.Println("Baglanti kodun:")
	fmt.Printf("  %s\n", room.RoomID)
	if cfg.RoomPINDisplay {
		fmt.Println("Sifren:")
		fmt.Printf("  %s\n", room.PIN)
	}
	fmt.Println("----------------------------------------")
	fmt.Println("Bu pencereyi acik tut. Oturumu kapatmak")
	fmt.Println("icin Ctrl+C tuslarina bas.")
	fmt.Println("----------------------------------------")

	if err := runSignaling(cfg, room); err != nil { log.Fatal(err) }
}

func loadConfig(path string) (Config, error) {
	data, readErr := os.ReadFile(path)
	var cfg Config
	if readErr != nil {
		if !os.IsNotExist(readErr) { return Config{}, fmt.Errorf("cannot read %s: %w", path, readErr) }
		cfg = Config{WorkerURL: "https://waydisplay.bayaryusufemre.workers.dev", RoomPINDisplay: true, FFmpegPath: "ffmpeg"}
	} else if err := json.Unmarshal(data, &cfg); err != nil { return Config{}, err }
	if cfg.WorkerURL == "" { cfg.WorkerURL = "https://waydisplay.bayaryusufemre.workers.dev" }
	cfg.WorkerURL = strings.TrimRight(cfg.WorkerURL, "/")
	if cfg.FFmpegPath == "" { cfg.FFmpegPath = "ffmpeg" }
	changed := false
	if cfg.RoomID != "1a2b3c" { cfg.RoomID = "1a2b3c"; changed = true }
	if cfg.PIN != "072505" { cfg.PIN = "072505"; changed = true }
	if cfg.HostToken == "" { v, err := randomHex(32); if err != nil { return Config{}, err }; cfg.HostToken = v; changed = true }
	if changed || os.IsNotExist(readErr) { encoded, err := json.MarshalIndent(cfg, "", "  "); if err != nil { return Config{}, err }; if err := os.WriteFile(path, encoded, 0600); err != nil { return Config{}, fmt.Errorf("cannot save %s: %w", path, err) }; fmt.Printf("Sabit baglanti bilgileri %s dosyasina kaydedildi.\\n", path) }
	return cfg, nil
}

func randomHex(size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil { return "", err }
	return hex.EncodeToString(data), nil
}

func createRoom(cfg Config) (*Room, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	body, err := json.Marshal(map[string]string{"room_id": cfg.RoomID, "pin": cfg.PIN, "host_token": cfg.HostToken})
	if err != nil { return nil, err }
	req, err := http.NewRequest(http.MethodPost, cfg.WorkerURL+"/api/rooms", strings.NewReader(string(body)))
	if err != nil { return nil, err }
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2048)); return nil, fmt.Errorf("worker returned %s: %s", resp.Status, responseBody) }
	var room Room
	if err := json.NewDecoder(resp.Body).Decode(&room); err != nil { return nil, err }
	if room.RoomID != cfg.RoomID || room.PIN != cfg.PIN || room.HostToken != cfg.HostToken { return nil, fmt.Errorf("worker credentials do not match config.json") }
	return &room, nil
}
func runSignaling(cfg Config, room *Room) error {
	u, err := url.Parse(cfg.WorkerURL)
	if err != nil { return err }
	if u.Scheme == "https" { u.Scheme = "wss" } else if u.Scheme == "http" { u.Scheme = "ws" } else { return fmt.Errorf("worker_url must use http or https") }
	u.Path = "/signal/" + room.RoomID
	q := u.Query()
	q.Set("role", "host")
	q.Set("token", room.HostToken)
	u.RawQuery = q.Encode()

	conn, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil { return fmt.Errorf("signaling connection failed: %w", err) }
	defer conn.Close()

	var peer *webrtc.PeerConnection
	var track *webrtc.TrackLocalStaticSample
	var audioTrack *webrtc.TrackLocalStaticRTP
	var ffmpeg *exec.Cmd
	var ffmpegDone chan error
	var audioFFmpeg *exec.Cmd
	var audioCapture *exec.Cmd
	var audioConn *net.UDPConn
	var currentTier = "balanced"
	tierVotes := map[string]int{}

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			if ffmpeg != nil && ffmpeg.Process != nil { _ = ffmpeg.Process.Kill() }
			if audioFFmpeg != nil && audioFFmpeg.Process != nil { _ = audioFFmpeg.Process.Kill() }
			if audioCapture != nil && audioCapture.Process != nil { _ = audioCapture.Process.Kill() }
			if audioConn != nil { _ = audioConn.Close() }
			if peer != nil { _ = peer.Close() }
			return err
		}
		var msg struct {
			Type      string                   `json:"type"`
			Action    string                   `json:"action"`
			Key       string                   `json:"key"`
			X         float64                  `json:"x"`
			Y         float64                  `json:"y"`
			Buttons   uint16                   `json:"buttons"`
			LT        uint8                    `json:"lt"`
			Loss      float64                  `json:"loss"`
			RTT       float64                  `json:"rtt"`
			RT        uint8                    `json:"rt"`
			LX        int16                    `json:"lx"`
			LY        int16                    `json:"ly"`
			RX        int16                    `json:"rx"`
			RY        int16                    `json:"ry"`
			SDP       string                   `json:"sdp"`
			Candidate *webrtc.ICECandidateInit `json:"candidate"`
		}
		if err := json.Unmarshal(payload, &msg); err != nil { continue }

		switch msg.Type {
		case "gamepad":
			if err := updateVirtualGamepad(msg.Buttons, msg.LT, msg.RT, msg.LX, msg.LY, msg.RX, msg.RY); err != nil {
				log.Printf("Virtual gamepad error: %v", err)
			}
		case "network":
			if peer != nil && track != nil {
				target := chooseStreamTier(msg.Loss, msg.RTT)
				if target != currentTier {
					tierVotes[target]++
					if tierVotes[target] >= tierThreshold(currentTier, target) {
						if ffmpeg != nil && ffmpeg.Process != nil {
							_ = ffmpeg.Process.Kill()
							_ = ffmpeg.Wait()
						}
						var captureErr error
						ffmpeg, ffmpegDone, captureErr = startScreenCapture(cfg.FFmpegPath, track, target)
						if captureErr != nil {
							log.Printf("Adaptive video restart failed: %v", captureErr)
						} else {
							currentTier = target
							tierVotes = map[string]int{}
							done := ffmpegDone
							go func() { if waitErr := <-done; waitErr != nil { log.Printf("Video pipeline stopped: %v", waitErr) } }()
							log.Printf("Adaptif yayin: %s (loss %.1f%%, RTT %.0f ms)", currentTier, msg.Loss*100, msg.RTT*1000)
						}
					}
				} else {
					tierVotes = map[string]int{}
				}
			}
		case "input":
			if strings.HasPrefix(msg.Action, "key_") {
				if err := handleRemoteKey(msg.Action, msg.Key); err != nil { log.Printf("Remote key error: %v", err) }
			} else if err := handleRemoteInput(msg.Action, msg.X, msg.Y); err != nil { log.Printf("Remote input error: %v", err) }
		case "viewer-ready":
			// A newly joined viewer always gets a fresh peer and capture process.
			// This also recovers after DXGI/FFmpeg exits while a previous peer is stale.
			if peer != nil {
				_ = peer.Close()
				peer = nil
			}
			if ffmpeg != nil && ffmpeg.Process != nil {
				_ = ffmpeg.Process.Kill()
				_ = ffmpeg.Wait()
				ffmpeg = nil
			}
			if audioFFmpeg != nil && audioFFmpeg.Process != nil { _ = audioFFmpeg.Process.Kill(); _ = audioFFmpeg.Wait(); audioFFmpeg = nil }
			if audioCapture != nil && audioCapture.Process != nil { _ = audioCapture.Process.Kill(); _ = audioCapture.Wait(); audioCapture = nil }
			if audioConn != nil { _ = audioConn.Close(); audioConn = nil }
			track = nil
			audioTrack = nil
			currentTier = "balanced"
			tierVotes = map[string]int{}
			peer, err = newH264PeerConnection()
			if err != nil { return fmt.Errorf("WebRTC initialization failed: %w", err) }
			track, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64002a"}, "screen", "waydisplay")
			if err != nil { return err }
			sender, err := peer.AddTrack(track)
			if err != nil { return err }
			go func() { buf := make([]byte, 1500); for { if _, _, readErr := sender.Read(buf); readErr != nil { return } } }()
			audioTrack, err = webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1"}, "audio", "waydisplay")
			if err != nil { return fmt.Errorf("Opus track initialization failed: %w", err) }
			audioSender, err := peer.AddTrack(audioTrack)
			if err != nil { return err }
			go func() { buf := make([]byte, 1500); for { if _, _, readErr := audioSender.Read(buf); readErr != nil { return } } }()
			peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
				log.Printf("WebRTC state: %s", state.String())
			})
			gatherComplete := webrtc.GatheringCompletePromise(peer)
			offer, err := peer.CreateOffer(nil)
			if err != nil { return err }
			if err = peer.SetLocalDescription(offer); err != nil { return err }
			<-gatherComplete
			if err = conn.WriteJSON(map[string]interface{}{"type": "offer", "sdp": peer.LocalDescription().SDP}); err != nil { return err }
			log.Println("Viewer bulundu; WebRTC teklifi gonderildi.")

		case "answer":
			if peer == nil { continue }
			if err := peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: msg.SDP}); err != nil {
				log.Printf("WebRTC answer error: %v", err)
				continue
			}
			if ffmpeg == nil {
				ffmpeg, ffmpegDone, err = startScreenCapture(cfg.FFmpegPath, track, currentTier)
				if err != nil { return err }
				done := ffmpegDone
				go func() { if waitErr := <-done; waitErr != nil { log.Printf("Video pipeline stopped: %v", waitErr) } }()
				audioFFmpeg, audioCapture, audioConn, err = startAudioCapture(cfg.FFmpegPath, audioTrack)
				if err != nil { log.Printf("Sistem sesi yakalanamadi (video devam ediyor): %v", err) } else { log.Println("Sistem sesi yakalama baslatildi (WASAPI loopback / Opus).") }
				log.Println("DXGI ekran yakalama baslatildi (adaptif FPS/bitrate).")
			}

		case "candidate":
			if peer != nil && msg.Candidate != nil {
				if err := peer.AddICECandidate(*msg.Candidate); err != nil { log.Printf("ICE candidate error: %v", err) }
			}
		case "ping":
			_ = conn.WriteJSON(map[string]string{"type": "pong"})
		}
	}
}

// FFmpeg ddagrab captures through DXGI and keeps D3D11 frames on the GPU.
// NVENC consumes those hardware frames directly: no raw BGRA pipe or CPU frame copies.
type streamTier struct { bitrate string; fps int }
func tierSettings(tier string) streamTier {
	switch tier {
	case "ultra": return streamTier{bitrate:"650k", fps:24}
	case "low": return streamTier{bitrate:"1400k", fps:30}
	case "balanced": return streamTier{bitrate:"3200k", fps:45}
	default: return streamTier{bitrate:"6000k", fps:60}
	}
}
func chooseStreamTier(loss, rtt float64) string {
	if loss >= 0.15 || rtt >= 0.65 { return "ultra" }
	if loss >= 0.08 || rtt >= 0.38 { return "low" }
	if loss >= 0.035 || rtt >= 0.24 { return "balanced" }
	return "high"
}
func tierThreshold(current, target string) int {
	// Drop quickly on a deteriorating link; require more samples before upgrading.
	order := map[string]int{"ultra":0,"low":1,"balanced":2,"high":3}
	if order[target] < order[current] { return 2 }
	return 5
}

func startScreenCapture(ffmpegPath string, track *webrtc.TrackLocalStaticSample, tier string) (*exec.Cmd, chan error, error) {
	path, err := exec.LookPath(ffmpegPath)
	if err != nil {
		// Prefer the FFmpeg binary bundled beside the host executable.
		if exe, exeErr := os.Executable(); exeErr == nil {
			bundled := filepath.Join(filepath.Dir(exe), "ffmpeg.exe")
			if _, statErr := os.Stat(bundled); statErr == nil {
				path = bundled
				err = nil
			}
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("FFmpeg bulunamadi. Waydisplay klasorunde ffmpeg.exe olmali veya ffmpeg_path ayarlanmalı")
	}

	settings := tierSettings(tier)
	cmd := exec.Command(path,
		"-hide_banner", "-loglevel", "warning",
		"-f", "lavfi", "-i", fmt.Sprintf("ddagrab=output_idx=0:framerate=%d:draw_mouse=1", settings.fps),
		"-c:v", "h264_nvenc",
		"-preset", "p1", "-tune", "ull", "-rc", "cbr",
		"-b:v", settings.bitrate, "-maxrate", settings.bitrate, "-bufsize", "500k", "-rc-lookahead", "0",
		"-profile:v", "high", "-g", fmt.Sprint(settings.fps), "-bf", "0",
		"-zerolatency", "1", "-delay", "0", "-aud", "1",
		"-fps_mode", "cfr", "-r", fmt.Sprint(settings.fps), "-enc_time_base", fmt.Sprintf("1:%d", settings.fps), "-f", "h264", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("DXGI/NVENC pipeline baslatilamadi: %w", err)
	}

	done := make(chan error, 1)
	go func() {
		reader := &h264AccessUnitReader{reader: bufio.NewReader(stdout)}
		duration := time.Second / time.Duration(settings.fps)
		for {
			frame, readErr := reader.Read()
			if readErr != nil {
				if readErr == io.EOF {
					done <- nil
				} else {
					done <- fmt.Errorf("H.264 akisi okunamadi: %w", readErr)
				}
				return
			}
			if len(frame) == 0 {
				continue
			}
			if writeErr := track.WriteSample(media.Sample{Data: frame, Duration: duration}); writeErr != nil {
				log.Printf("H.264 frame send failed: %v", writeErr)
			}
		}
	}()
	return cmd, done, nil
}

 // h264AccessUnitReader splits Annex-B H.264 output at Access Unit Delimiters
 // (NAL type 9), so each WebRTC sample contains one encoded video frame.
 type h264AccessUnitReader struct {
 	reader *bufio.Reader
 	pending []byte
 }
 
 func (r *h264AccessUnitReader) Read() ([]byte, error) {
 	buf := append([]byte(nil), r.pending...)
 	r.pending = nil
 	for {
 		b, err := r.reader.ReadByte()
 		if err != nil {
 			if len(buf) > 0 { return buf, nil }
 			return nil, err
 		}
 		buf = append(buf, b)
 		n := len(buf)
 		if n >= 5 && buf[n-5] == 0 && buf[n-4] == 0 && buf[n-3] == 0 && buf[n-2] == 1 && (buf[n-1]&0x1f) == 9 {
 			if n-5 > 0 {
 				frame := append([]byte(nil), buf[:n-5]...)
 				r.pending = append([]byte(nil), buf[n-5:]...)
 				return frame, nil
 			}
 		} else if n >= 4 && buf[n-4] == 0 && buf[n-3] == 0 && buf[n-2] == 1 && (buf[n-1]&0x1f) == 9 {
 			if n-4 > 0 {
 				frame := append([]byte(nil), buf[:n-4]...)
 				r.pending = append([]byte(nil), buf[n-4:]...)
 				return frame, nil
 			}
 		}
 	}
 }

func newH264PeerConnection() (*webrtc.PeerConnection, error) {
	mediaEngine := &webrtc.MediaEngine{}
	if err := mediaEngine.RegisterDefaultCodecs(); err != nil {
		return nil, fmt.Errorf("default codec registration failed: %w", err)
	}
	highProfile := webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264,
			ClockRate: 90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64002a",
			RTCPFeedback: []webrtc.RTCPFeedback{
				{Type: "nack"},
				{Type: "nack", Parameter: "pli"},
				{Type: "goog-remb"},
				{Type: "ccm", Parameter: "fir"},
			},
		},
		PayloadType: 114,
	}
	if err := mediaEngine.RegisterCodec(highProfile, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, fmt.Errorf("H.264 High profile registration failed: %w", err)
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(mediaEngine))
	return api.NewPeerConnection(newPeerConfiguration())
}

func newPeerConfiguration() webrtc.Configuration {
	return webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}}
}
