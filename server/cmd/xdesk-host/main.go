package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"xdesk/server/internal/hostagent"
)

func main() {
	serverURL := flag.String("server", envOr("XDESK_SERVER_URL", "http://localhost:8080"), "XDesk server base URL")
	token := flag.String("token", envOr("XDESK_TOKEN", ""), "Pre-authenticated JWT token (used by desktop sidecar)")
	username := flag.String("username", envOr("XDESK_USERNAME", ""), "Account username")
	password := flag.String("password", envOr("XDESK_PASSWORD", ""), "Account password")
	deviceID := flag.String("id", envOr("XDESK_DEVICE_ID", ""), "Persistent device ID (optional)")
	deviceName := flag.String("name", envOr("XDESK_DEVICE_NAME", ""), "Device display name (optional)")
	fps := flag.Int("fps", 0, "Target capture FPS (0 = auto match display refresh rate up to 120)")
	bitrate := flag.Int("bitrate", 8000, "Target H.264 bitrate in kbps")
	lockOnDisconnect := flag.Bool("lock-on-disconnect", false, "Lock Windows workstation when last viewer disconnects")
	virtualDisplay := flag.Bool("virtual-display", false, "Create virtual display on supported platforms (macOS)")
	virtualRes := flag.String("virtual-res", "2560x1440", "Virtual display resolution WxH (e.g. 2560x1440, 3840x2160)")
	privacyScreen := flag.Bool("privacy-screen", false, "Mute local speakers while remote viewer is connected")
	ppid := flag.Int("ppid", 0, "Parent PID to monitor; exit automatically if parent dies")
	flag.Parse()

	if *token == "" && (*username == "" || *password == "") {
		log.Fatal("usage: xdesk-host -server http://your-server:8080 (-token <jwt> | -username <user> -password <pass>)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if os.Getenv("XDESK_PARENT_PIPE") == "1" {
		go func() { var b [1]byte; _, _ = os.Stdin.Read(b[:]); stop() }()
	}

	if *ppid > 0 && runtime.GOOS != "windows" {
		go func(expected int) {
			t := time.NewTicker(1 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if os.Getppid() != expected {
						log.Printf("[host] parent process %d exited; shutting down", expected)
						stop()
						return
					}
				}
			}
		}(*ppid)
	}

	vw, vh := 2560, 1440
	if parts := strings.Split(strings.ToLower(strings.TrimSpace(*virtualRes)), "x"); len(parts) == 2 {
		if w, err := strconv.Atoi(parts[0]); err == nil && w >= 640 && w <= 7680 {
			vw = w
		}
		if h, err := strconv.Atoi(parts[1]); err == nil && h >= 480 && h <= 4320 {
			vh = h
		}
	}

	agent := hostagent.NewAgent(hostagent.Config{
		ServerURL:            *serverURL,
		Token:                *token,
		Username:             *username,
		Password:             *password,
		DeviceID:             *deviceID,
		DeviceName:           *deviceName,
		FPS:                  *fps,
		BitrateKbps:          *bitrate,
		LockOnDisconnect:     *lockOnDisconnect,
		VirtualDisplay:       *virtualDisplay,
		VirtualDisplayWidth:  vw,
		VirtualDisplayHeight: vh,
		PrivacyScreen:        *privacyScreen,
	})

	if err := agent.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("host agent exited with error: %v", err)
	}
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
