package main

import (
	"bufio"
	"encoding/binary"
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
			track, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8}, "screen", "waydisplay")
			if err != nil { return err }
			sender, err := peer.AddTrack(track)
			if err != nil { return err }
			go func() {
				buf := make([]byte, 1500)
				for { if _, _, readErr := sender.Read(buf); readErr != nil { return } }
			}()
			peer.OnICECandidate(func(candidate *webrtc.ICECandidate) {
				if candidate != nil {
					if writeErr := conn.WriteJSON(map[string]interface{}{"type": "candidate", "candidate": candidate.ToJSON()}); writeErr != nil {
						log.Printf("ICE candidate send failed: %v", writeErr)
					}
				}
			})
			peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
				log.Printf("WebRTC state: %s", state.String())
			})
			offer, err := peer.CreateOffer(nil)
			if err != nil { return err }
			if err = peer.SetLocalDescription(offer); err != nil { return err }
			if err = conn.WriteJSON(map[string]interface{}{"type": "offer", "sdp": offer.SDP}); err != nil { return err }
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
				go func() { if waitErr := <-ffmpegDone; waitErr != nil { log.Printf("FFmpeg stopped: %v", waitErr) } }()
				log.Println("Ekran aktarimi baslatildi.")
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

func startScreenCapture(ffmpegPath string, track *webrtc.TrackLocalStaticSample) (*exec.Cmd, chan error, error) {
	path, err := exec.LookPath(ffmpegPath)
	if err != nil {
		return nil, nil, fmt.Errorf("FFmpeg bulunamadi. FFmpeg'i kur veya config.json icindeki ffmpeg_path alanina ffmpeg.exe yolunu yaz")
	}
	cmd := exec.Command(path,
		"-hide_banner", "-loglevel", "error",
		"-f", "gdigrab", "-framerate", "30", "-i", "desktop",
		"-an", "-c:v", "libvpx", "-deadline", "realtime", "-cpu-used", "8",
		"-b:v", "2M", "-g", "30", "-f", "ivf", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil { return nil, nil, err }
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { return nil, nil, fmt.Errorf("FFmpeg baslatilamadi: %w", err) }
	done := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		header := make([]byte, 32)
		if _, readErr := io.ReadFull(reader, header); readErr != nil { done <- fmt.Errorf("IVF basligi okunamadi: %w", readErr); return }
		if string(header[:4]) != "DKIF" { done <- fmt.Errorf("FFmpeg VP8/IVF cikisi vermedi"); return }
		fps := binary.LittleEndian.Uint16(header[16:18])
		if fps == 0 { fps = 30 }
		duration := time.Second / time.Duration(fps)
		for {
			frameHeader := make([]byte, 12)
			if _, readErr := io.ReadFull(reader, frameHeader); readErr != nil {
				if readErr != io.EOF { done <- readErr } else { done <- nil }
				return
			}
			size := binary.LittleEndian.Uint32(frameHeader[:4])
			if size == 0 || size > 16*1024*1024 { done <- fmt.Errorf("gecersiz video frame boyutu"); return }
			frame := make([]byte, size)
			if _, readErr := io.ReadFull(reader, frame); readErr != nil { done <- readErr; return }
			if writeErr := track.WriteSample(media.Sample{Data: frame, Duration: duration}); writeErr != nil {
				log.Printf("Video frame send failed: %v", writeErr)
			}
		}
	}()
	return cmd, done, nil
}

func newPeerConfiguration() webrtc.Configuration {
	return webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}}
}
