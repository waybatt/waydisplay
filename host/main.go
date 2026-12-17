package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/go-mswin/screencapture"
)

type Config struct {
	WorkerURL      string `json:"worker_url"`
	RoomPINDisplay bool   `json:"room_pin_display"`
	FFmpegPath     string `json:"ffmpeg_path"`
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
	room, err := createRoom(cfg.WorkerURL)
	if err != nil { log.Fatalf("room creation failed: %v", err) }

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
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) { return Config{}, fmt.Errorf("cannot read %s: %w", path, err) }
		cfg := Config{WorkerURL: "https://waydisplay.bayaryusufemre.workers.dev", RoomPINDisplay: true, FFmpegPath: "ffmpeg"}
		data, marshalErr := json.MarshalIndent(cfg, "", "  ")
		if marshalErr != nil { return Config{}, marshalErr }
		if writeErr := os.WriteFile(path, data, 0600); writeErr != nil { return Config{}, fmt.Errorf("cannot create %s: %w", path, writeErr) }
		fmt.Printf("Ilk ayarlar %s dosyasina kaydedildi.\n", path)
		return cfg, nil
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil { return Config{}, err }
	if cfg.WorkerURL == "" { return Config{}, fmt.Errorf("worker_url is required") }
	cfg.WorkerURL = strings.TrimRight(cfg.WorkerURL, "/")
	if cfg.FFmpegPath == "" { cfg.FFmpegPath = "ffmpeg" }
	return cfg, nil
}

func createRoom(base string) (*Room, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest(http.MethodPost, base+"/api/rooms", nil)
	if err != nil { return nil, err }
	resp, err := client.Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("worker returned %s: %s", resp.Status, body)
	}
	var room Room
	if err := json.NewDecoder(resp.Body).Decode(&room); err != nil { return nil, err }
	if room.RoomID == "" || room.HostToken == "" { return nil, fmt.Errorf("worker returned incomplete room credentials") }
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
	var ffmpeg *exec.Cmd
	var ffmpegDone chan error

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			if ffmpeg != nil && ffmpeg.Process != nil { _ = ffmpeg.Process.Kill() }
			if peer != nil { _ = peer.Close() }
			return err
		}
		var msg struct {
			Type      string                   `json:"type"`
			SDP       string                   `json:"sdp"`
			Candidate *webrtc.ICECandidateInit `json:"candidate"`
		}
		if err := json.Unmarshal(payload, &msg); err != nil { continue }

		switch msg.Type {
		case "viewer-ready":
			if peer != nil { continue }
			peer, err = webrtc.NewPeerConnection(newPeerConfiguration())
			if err != nil { return fmt.Errorf("WebRTC initialization failed: %w", err) }
			track, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000}, "screen", "waydisplay")
			if err != nil { return err }
			sender, err := peer.AddTrack(track)
			if err != nil { return err }
			go func() {
				buf := make([]byte, 1500)
				for { if _, _, readErr := sender.Read(buf); readErr != nil { return } }
			}()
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
				ffmpeg, ffmpegDone, err = startScreenCapture(cfg.FFmpegPath, track)
				if err != nil { return err }
				go func() { if waitErr := <-ffmpegDone; waitErr != nil { log.Printf("Video pipeline stopped: %v", waitErr) } }()
				log.Println("DXGI ekran yakalama baslatildi (60 FPS hedefi).")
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

// DXGI Desktop Duplication supplies frames; NVIDIA NVENC encodes H.264 for WebRTC.
// Capture currently crosses CPU memory; direct GPU-texture-to-NVENC is a later optimization.
func startScreenCapture(ffmpegPath string, track *webrtc.TrackLocalStaticSample) (*exec.Cmd, chan error, error) {
	path, err := exec.LookPath(ffmpegPath)
	if err != nil {
		return nil, nil, fmt.Errorf("gecici video kodlayici bulunamadi. FFmpeg yolunu config.json icindeki ffmpeg_path alanina yaz")
	}

	ctx, cancel := context.WithCancel(context.Background())
	displays, err := screencapture.Displays(ctx)
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("ekranlar listelenemedi: %w", err)
	}
	if len(displays) == 0 {
		cancel()
		return nil, nil, fmt.Errorf("sistemde yakalanabilir ekran bulunamadi")
	}
	var display = displays[0]
	for _, candidate := range displays {
		if candidate.Primary { display = candidate; break }
	}
	capture, err := screencapture.CaptureDisplay(ctx, display, screencapture.Options{
		FPS: 60, Backend: screencapture.BackendDuplication, QueueDepth: 3,
	})
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("DXGI Desktop Duplication baslatilamadi: %w", err)
	}
	log.Printf("DXGI: %s, %dx%d, %s", display.DeviceName, display.PixelWidth, display.PixelHeight, capture.Path())

	cmd := exec.Command(path,
		"-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pixel_format", "bgra", "-video_size", fmt.Sprintf("%dx%d", display.PixelWidth, display.PixelHeight),
		"-framerate", "60", "-i", "pipe:0",
		"-an", "-vf", "format=yuv420p", "-c:v", "h264_nvenc",
		"-preset", "p1", "-tune", "ull", "-rc", "cbr",
		"-b:v", "12M", "-maxrate", "12M", "-bufsize", "2M",
		"-profile:v", "high", "-g", "60", "-bf", "0",
		"-zerolatency", "1", "-delay", "0", "-aud", "1",
		"-f", "h264", "pipe:1")
	stdin, err := cmd.StdinPipe()
	if err != nil { cancel(); capture.Close(); return nil, nil, err }
	stdout, err := cmd.StdoutPipe()
	if err != nil { cancel(); capture.Close(); return nil, nil, err }
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { cancel(); capture.Close(); return nil, nil, fmt.Errorf("video encoder baslatilamadi: %w", err) }

	done := make(chan error, 1)
	go func() {
		defer cancel()
		defer capture.Close()
		defer stdin.Close()
		readerDone := make(chan error, 1)
		go func() {
			reader := &h264AccessUnitReader{reader: bufio.NewReader(stdout)}
			duration := time.Second / 60
			for {
				frame, readErr := reader.Read()
				if readErr != nil {
					readerDone <- readErr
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

		frame, waitErr := capture.WaitFrame(ctx)
		if waitErr != nil { done <- fmt.Errorf("DXGI ilk kare alinamadi: %w", waitErr); _ = cmd.Process.Kill(); return }
		frameBytes := make([]byte, frame.TightLen())
		if _, err := frame.CopyTight(frameBytes); err != nil { done <- err; _ = cmd.Process.Kill(); return }
		ticker := time.NewTicker(time.Second / 60)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = stdin.Close()
				if cmd.Process != nil { _ = cmd.Process.Kill() }
				done <- <-readerDone
				return
			case <-ticker.C:
				if latest, fresh := capture.Frame(); fresh {
					if len(frameBytes) != latest.TightLen() {
						done <- fmt.Errorf("ekran cozunurlugu aktarim sirasinda degisti")
						_ = cmd.Process.Kill()
						return
					}
					if _, err := latest.CopyTight(frameBytes); err != nil {
						done <- err
						_ = cmd.Process.Kill()
						return
					}
				}
				if _, err := stdin.Write(frameBytes); err != nil {
					done <- fmt.Errorf("kodlayiciya kare gonderilemedi: %w", err)
					_ = cmd.Process.Kill()
					return
				}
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

func newPeerConfiguration() webrtc.Configuration {
	return webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}}
}
