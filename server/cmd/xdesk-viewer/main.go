package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer"
)

func nativeCodecPreference(preference string, av1 bool) string {
	preference = strings.ToLower(strings.TrimSpace(preference))
	if preference == "av1" && !av1 {
		return "auto"
	}
	return preference
}

func main() {
	runtime.LockOSThread()

	serverURL := flag.String("server", product.DefaultServerURL, "XDesk server base URL")
	insecureTLS := flag.Bool("insecure-tls", strings.EqualFold(os.Getenv("XDESK_INSECURE_TLS"), "true") || os.Getenv("XDESK_INSECURE_TLS") == "1", "Skip HTTPS certificate verification for the configured server")
	token := flag.String("token", os.Getenv("XDESK_TOKEN"), "Auth JWT token (prefer XDESK_TOKEN env var)")
	deviceID := flag.String("device-id", "", "Target host device ID")
	deviceName := flag.String("device-name", "Remote Desktop", "Target host display name")
	quality := flag.String("quality", "", "Stream quality preset (original|balanced|eco)")
	fps := flag.Int("fps", 0, "Target FPS cap")
	videoLimit := flag.Int("video-limit-kbps", 0, "Video bitrate ceiling across routes (0 uses the quality preset)")
	flag.Parse()
	if *insecureTLS {
		if err := stream.SetInsecureServerTLS(*serverURL, true); err != nil {
			fmt.Fprintf(os.Stderr, "invalid --insecure-tls: %v\n", err)
			os.Exit(2)
		}
	}

	if strings.TrimSpace(*token) == "" || strings.TrimSpace(*deviceID) == "" {
		fmt.Fprintln(os.Stderr, "usage: XDESK_TOKEN=<jwt> xdesk-viewer --server <url> --device-id <id>")
		os.Exit(2)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	var streamHint sync.Once
	var hdr10Active atomic.Bool
	preference := strings.ToLower(strings.TrimSpace(os.Getenv("XDESK_CODEC")))
	deviceOS := strings.ToLower(strings.TrimSpace(os.Getenv("XDESK_DEVICE_OS")))
	// Desktop hosts only start AV1 on request. A mobile screen share
	// uses a fixed encoder, so automatic mode must probe there too.
	av1 := (preference == "av1" || viewer.IsMobileShare(deviceOS)) && viewer.NativeAV1Supported()
	hdr10 := os.Getenv("XDESK_HDR10") == "1" && viewer.NativeHDR10Supported()

	sess := viewer.NewSession(viewer.Config{
		WaitForPresentation: true,
		NativeFileClipboard: true,
		ParallelDirect:      true,
		ServerURL:           *serverURL,
		ViewOnly:            os.Getenv("XDESK_VIEW_ONLY") == "1",
		AudioEnabled:        os.Getenv("XDESK_AUDIO") == "1",
		ClipboardMode:       os.Getenv("XDESK_CLIPBOARD_MODE"),
		DeviceOS:            deviceOS,
		ABREnabled:          os.Getenv("XDESK_ABR") == "1",
		CmdCtrlSwap:         os.Getenv("XDESK_CMD_CTRL_SWAP") == "1",
		Chroma444:           os.Getenv("XDESK_CHROMA_444") == "1",
		Codec:               nativeCodecPreference(preference, av1),
		AV1:                 av1,
		HDR10:               hdr10,
		SmartMouseMode:      os.Getenv("XDESK_SMART_MOUSE"),
		TransportMode:       os.Getenv("XDESK_TRANSPORT"),
		Theme:               os.Getenv("XDESK_THEME"),
		Token:               *token,
		DeviceID:            *deviceID,
		DeviceName:          *deviceName,
		Quality:             *quality,
		FPSCap:              *fps,
		VideoLimitKbps:      *videoLimit,
	}, viewer.Callbacks{
		OnPCM:                     viewer.PlayNativePCM,
		OnClipboard:               viewer.SetNativeClipboard,
		OnClipboardImage:          viewer.SetNativeClipboardImage,
		OnStreamState:             viewer.SetNativeStreamState,
		OnRemoteCursorUnavailable: viewer.RestoreNativePointer,
		OnDisplays:                viewer.SetNativeDisplays,
		OnHDR10:                   hdr10Active.Store,
		OnVideoFrame: func(data []byte, codec string) {
			viewer.EnqueueNativeFrame(data, codec, hdr10Active.Load())
		},
		OnVideoPresented: func() {
			streamHint.Do(func() {
				if os.Getenv("XDESK_VIEW_ONLY") != "1" && claimStreamHint() {
					viewer.ShowNativeStreamHint()
				}
			})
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
		OnCursorState: viewer.SetNativeCursorLock,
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

func claimStreamHint() bool {
	base := os.Getenv("APPDATA")
	if base == "" {
		base, _ = os.UserHomeDir()
	}
	if base == "" {
		return false
	}
	dir := filepath.Join(base, ".xdesk")
	if os.MkdirAll(dir, 0700) != nil {
		return false
	}
	marker, err := os.OpenFile(filepath.Join(dir, "native-stream-hint-seen"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	_ = marker.Close()
	return true
}
