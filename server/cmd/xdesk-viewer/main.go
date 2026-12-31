package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer"
)

var startRecoveryDiagnostic func(*viewer.Session, context.Context)

func viewerAccessKey(ctx context.Context, server, token, deviceID string, managed bool) (string, error) {
	defer os.Unsetenv("XDESK_ENDPOINT_KEY")
	if !managed {
		return stream.RequestAccountKey(ctx, server, token, deviceID)
	}
	// The desktop launcher has already verified the host for this connection.
	key := os.Getenv("XDESK_ENDPOINT_KEY")
	if !endpointkey.Valid(key) {
		return "", endpointkey.ErrPairing
	}
	return key, nil
}

func nativeCodecPreference(preference string, av1 bool) string {
	preference = strings.ToLower(strings.TrimSpace(preference))
	if preference == "av1" && !av1 {
		return "auto"
	}
	return preference
}

// The device list is only a hint. The renderer rechecks actual dimensions
// on the decoder device before accepting automatic hardware AV1.
func nativeDisplayHints(resolution, refreshRate string) (width, height, refresh int) {
	size := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(resolution)), "×", "x")
	w, h, _ := strings.Cut(size, "x")
	width, _ = strconv.Atoi(strings.TrimSpace(w))
	height, _ = strconv.Atoi(strings.TrimSpace(h))
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 {
		width, height = 1920, 1080
	}
	refresh, _ = strconv.Atoi(strings.TrimSpace(refreshRate))
	if refresh <= 1 || refresh > 1000 {
		refresh = 0
	}
	return
}

// A slow driver must not hold up the default session. A late result can
// still be used after the first picture, without opening a second decoder.
func startAutomaticAV1Probe(probe func() bool, budget time.Duration) (bool, func() bool) {
	result := make(chan bool, 1)
	go func() { result <- probe() }()
	select {
	case available := <-result:
		return available, nil
	case <-time.After(budget):
		return false, sync.OnceValue(func() bool { return <-result })
	}
}

func main() {
	runtime.LockOSThread()

	serverURL := flag.String("server", product.DefaultServerURL, "XDesk server base URL")
	serverPin := flag.String("server-cert-sha256", os.Getenv("XDESK_SERVER_CERT_SHA256"), "SHA-256 fingerprint of the trusted HTTPS server leaf certificate")
	token := flag.String("token", os.Getenv("XDESK_TOKEN"), "Auth JWT token (prefer XDESK_TOKEN env var)")
	deviceID := flag.String("device-id", "", "Target host device ID")
	deviceName := flag.String("device-name", "Remote Desktop", "Target host display name")
	quality := flag.String("quality", "", "Stream quality preset (original|balanced|eco)")
	fps := flag.Int("fps", 0, "Target FPS cap")
	videoLimit := flag.Int("video-limit-kbps", 0, "Video bitrate ceiling across routes (0 uses the quality preset)")
	flag.Parse()
	if *serverPin != "" {
		if err := stream.SetPinnedServerTLS(*serverURL, *serverPin); err != nil {
			fmt.Fprintf(os.Stderr, "invalid --server-cert-sha256: %v\n", err)
			os.Exit(2)
		}
	}

	if strings.TrimSpace(*token) == "" || strings.TrimSpace(*deviceID) == "" {
		fmt.Fprintln(os.Stderr, "usage: XDESK_TOKEN=<jwt> xdesk-viewer --server <url> --device-id <id>")
		os.Exit(2)
	}

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithCancelCause(signalCtx)
	defer cancel(nil)
	managed := os.Getenv("XDESK_PARENT_PIPE") == "1"
	log.Printf("[viewer-lifecycle] pid=%d parent_pid=%d event=started managed=%t", os.Getpid(), os.Getppid(), managed)
	if managed {
		go func() {
			var b [1]byte
			n, err := os.Stdin.Read(b[:])
			reason := "parent_pipe_read_error"
			switch {
			case n > 0:
				reason = "parent_pipe_message"
			case errors.Is(err, io.EOF):
				reason = "parent_pipe_eof"
			}
			log.Printf("[viewer-lifecycle] pid=%d parent_pid=%d event=%s", os.Getpid(), os.Getppid(), reason)
			cancel(errors.New(reason))
		}()
	}
	endpointKey, err := viewerAccessKey(ctx, *serverURL, *token, *deviceID, managed)
	if err != nil {
		log.Fatalf("[viewer] %v", err)
	}
	var streamHint sync.Once
	var hdr10Active atomic.Bool
	preference := strings.ToLower(strings.TrimSpace(os.Getenv("XDESK_CODEC")))
	deviceOS := strings.ToLower(strings.TrimSpace(os.Getenv("XDESK_DEVICE_OS")))
	wantHDR10 := os.Getenv("XDESK_HDR10") == "1"
	hdr10 := wantHDR10 && viewer.NativeHDR10Supported()
	width, height, refresh := nativeDisplayHints(os.Getenv("XDESK_DEVICE_RESOLUTION"), os.Getenv("XDESK_DEVICE_REFRESH"))
	chroma444 := os.Getenv("XDESK_CHROMA_444") == "1"
	auto := !hdr10 && (preference == "" || preference == "auto")
	av1 := false
	var probeLater func() bool
	switch {
	case preference == "av1" || viewer.IsMobileShare(deviceOS):
		av1 = viewer.NativeAV1Supported(false, width, height)
	case auto:
		probeLater = func() bool { return viewer.NativeAV1Supported(true, width, height) }
		if !chroma444 && viewer.AutoAV1Candidate(deviceOS, *quality, *videoLimit) {
			av1, probeLater = startAutomaticAV1Probe(probeLater, 40*time.Millisecond)
		}
	}

	var sess *viewer.Session
	sess = viewer.NewSession(viewer.Config{
		EndpointKey:         endpointKey,
		WaitForPresentation: true,
		NativeFileClipboard: true,
		ParallelDirect:      true,
		ServerURL:           *serverURL,
		ViewOnly:            os.Getenv("XDESK_VIEW_ONLY") == "1",
		AudioEnabled:        os.Getenv("XDESK_AUDIO") == "1",
		ClipboardMode:       os.Getenv("XDESK_CLIPBOARD_MODE"),
		DeviceOS:            deviceOS,
		DeviceRefresh:       refresh,
		ABREnabled:          os.Getenv("XDESK_ABR") == "1",
		CmdCtrlSwap:         os.Getenv("XDESK_CMD_CTRL_SWAP") == "1",
		Chroma444:           chroma444,
		Codec:               nativeCodecPreference(preference, av1),
		AV1:                 av1,
		ProbeAV1:            probeLater,
		AV1Unavailable:      preference == "av1" && !av1,
		HDR10Unavailable:    wantHDR10 && !hdr10,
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
		OnDisplays: func(tabs []viewer.DisplayTab) {
			// The active desktop may have a different refresh rate from
			// the primary display advertised when the viewer was launched.
			for _, tab := range tabs {
				if tab.Active {
					sess.SetAV1Display(0, tab.RefreshRate)
					break
				}
			}
			viewer.SetNativeDisplays(tabs)
		},
		OnHDR10: hdr10Active.Store,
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
		err := sess.Start(ctx)
		log.Printf("[viewer-lifecycle] pid=%d event=session_return error_type=%T context_cause=%v", os.Getpid(), err, context.Cause(ctx))
		if err != nil && ctx.Err() == nil {
			log.Printf("[viewer] session stopped: %v", err)
			viewer.SetNativeStatus(viewer.Localized("连接已断开: ", "Disconnected: ")+err.Error(), "\x00")
		}
	}()
	if startRecoveryDiagnostic != nil {
		go startRecoveryDiagnostic(sess, ctx)
	}

	title := fmt.Sprintf("XDesk — %s", *deviceName)
	viewer.RunNativeUI(ctx, title, sess)
	log.Printf("[viewer-lifecycle] pid=%d event=native_ui_return context_cause=%v", os.Getpid(), context.Cause(ctx))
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
