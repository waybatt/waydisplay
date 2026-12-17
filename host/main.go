package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

type Config struct {
	WorkerURL      string `json:"worker_url"`
	RoomPINDisplay bool   `json:"room_pin_display"`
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
	if err != nil {
		log.Fatal(err)
	}
	room, err := createRoom(cfg.WorkerURL)
	if err != nil {
		log.Fatalf("room creation failed: %v", err)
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
	fmt.Println("Not: Ekran aktarimi henuz etkin degil.")
	fmt.Println("----------------------------------------")

	if err := runSignaling(cfg.WorkerURL, room); err != nil {
		log.Fatal(err)
	}
}

func loadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return Config{}, fmt.Errorf("cannot read %s: %w", path, err)
		}
		cfg := Config{
			WorkerURL:      "https://waydisplay.bayaryusufemre.workers.dev",
			RoomPINDisplay: true,
		}
		data, marshalErr := json.MarshalIndent(cfg, "", "  ")
		if marshalErr != nil {
			return Config{}, marshalErr
		}
		if writeErr := os.WriteFile(path, data, 0600); writeErr != nil {
			return Config{}, fmt.Errorf("cannot create %s: %w", path, writeErr)
		}
		fmt.Printf("Ilk ayarlar %s dosyasina kaydedildi.\n", path)
		return cfg, nil
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.WorkerURL == "" {
		return Config{}, fmt.Errorf("worker_url is required")
	}
	cfg.WorkerURL = strings.TrimRight(cfg.WorkerURL, "/")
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

func runSignaling(base string, room *Room) error {
	u, err := url.Parse(base)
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
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil { return err }
		var msg struct { Type string `json:"type"` }
		if err := json.Unmarshal(payload, &msg); err != nil { continue }
		switch msg.Type {
		case "viewer-ready":
			log.Println("Viewer connected; waiting for WebRTC offer implementation.")
		case "ping":
			_ = conn.WriteJSON(map[string]string{"type":"pong"})
		default:
			log.Printf("Received signaling message: %s", msg.Type)
		}
	}
}

// randomToken is shared by future host-side pairing flows.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil { return "", err }
	return hex.EncodeToString(b), nil
}

// captureCommand returns a platform-appropriate FFmpeg capture command.
// Capture and H.264 packetization are not wired into WebRTC in this prototype yet.
func captureCommand() *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("ffmpeg", "-hide_banner", "-f", "lavfi", "-i", "ddagrab=framerate=60", "-c:v", "h264_nvenc", "-tune", "ull", "-f", "h264", "pipe:1")
	}
	return exec.Command("ffmpeg", "-hide_banner", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30", "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-f", "h264", "pipe:1")
}

// newPeerConfiguration keeps ICE configuration in one place for TURN support.
func newPeerConfiguration() webrtc.Configuration {
	return webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}}
}

// avoid unused imports while keeping the scaffold's intended extension points explicit.
var _ = http.MethodGet
