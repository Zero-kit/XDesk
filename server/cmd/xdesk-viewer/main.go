package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"xdesk/server/internal/product"
	"xdesk/server/internal/viewer"
)

func main() {
	runtime.LockOSThread()

	serverURL := flag.String("server", product.DefaultServerURL, "XDesk server base URL")
	token := flag.String("token", os.Getenv("XDESK_TOKEN"), "Auth JWT token (prefer XDESK_TOKEN env var)")
	deviceID := flag.String("device-id", "", "Target host device ID")
	deviceName := flag.String("device-name", "Remote Desktop", "Target host display name")
	quality := flag.String("quality", "", "Stream quality preset (original|balanced|eco)")
	fps := flag.Int("fps", 0, "Target FPS cap")
	flag.Parse()

	if strings.TrimSpace(*token) == "" || strings.TrimSpace(*deviceID) == "" {
		fmt.Fprintln(os.Stderr, "usage: XDESK_TOKEN=<jwt> xdesk-viewer --server <url> --device-id <id>")
		os.Exit(2)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	sess := viewer.NewSession(viewer.Config{
		WaitForPresentation: true,
		ServerURL:           *serverURL,
		ViewOnly:            os.Getenv("XDESK_VIEW_ONLY") == "1",
		AudioEnabled:        os.Getenv("XDESK_AUDIO") == "1",
		ClipboardEnabled:    os.Getenv("XDESK_CLIPBOARD") == "1",
		ABREnabled:          os.Getenv("XDESK_ABR") == "1",
		CmdCtrlSwap:         os.Getenv("XDESK_CMD_CTRL_SWAP") == "1",
		Chroma444:           os.Getenv("XDESK_CHROMA_444") == "1",
		Codec:               os.Getenv("XDESK_CODEC"),
		SmartMouseMode:      os.Getenv("XDESK_SMART_MOUSE"),
		TransportMode:       os.Getenv("XDESK_TRANSPORT"),
		Theme:               os.Getenv("XDESK_THEME"),
		Token:               *token,
		DeviceID:            *deviceID,
		DeviceName:          *deviceName,
		Quality:             *quality,
		FPSCap:              *fps,
	}, viewer.Callbacks{
		OnPCM:            viewer.PlayNativePCM,
		OnClipboard:      viewer.SetNativeClipboard,
		OnClipboardImage: viewer.SetNativeClipboardImage,
		OnStreamState:    viewer.SetNativeStreamState,
		OnDisplays:       viewer.SetNativeDisplays,
		OnVideoFrame: func(annexB []byte, codec string) {
			viewer.EnqueueNativeFrame(annexB, codec == "H.265")
		},
		OnStatus: func(status string) {
			viewer.SetNativeStatus(status, "\x00")
		},
		OnStats: func(statsLine string) {
			viewer.SetNativeStatus("\x00", statsLine)
		},
		OnCursorShape: func(shape string) {
			viewer.SetNativeCursorShape(shape)
		},
		OnCursorImage: func(pngBase64 string, hotX, hotY int) {
			viewer.SetNativeCursorImage(pngBase64, hotX, hotY)
		},
		OnCursorState: func(locked bool, _, _ int) {
			viewer.SetNativeCursorLock(locked)
		},
		OnVideoRotation: func(degrees int) {
			viewer.SetNativeVideoRotation(degrees)
		},
		OnGamepadRumble: func(index int, large, small uint8) {
			viewer.SetNativeGamepadRumble(index, large, small)
		},
		OnError: func(msg string) {
			log.Printf("[viewer] error: %s", msg)
			viewer.SetNativeStatus(viewer.Localized("连接异常: ", "Connection error: ")+msg, "\x00")
		},
	})

	go func() {
		if err := sess.Start(ctx); err != nil && ctx.Err() == nil {
			log.Printf("[viewer] session stopped: %v", err)
			viewer.SetNativeStatus(viewer.Localized("连接已断开: ", "Disconnected: ")+err.Error(), "\x00")
		}
	}()

	title := fmt.Sprintf("XDesk — %s", *deviceName)
	viewer.RunNativeUI(title, sess)
	sess.Close()
}
