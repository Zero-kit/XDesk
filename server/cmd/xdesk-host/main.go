package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"xdesk/server/internal/endpointkey"

	"xdesk/server/internal/hostcredential"
	"xdesk/server/internal/portforward"
	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"

	"xdesk/server/internal/hostagent"
)

func init() {
	if runtime.GOOS == "darwin" {
		runtime.LockOSThread()
	}
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "-service-elevation-worker" {
		if err := hostagent.RunWindowsServiceElevationWorker(os.Args[2]); err != nil {
			log.Fatalf("[service] elevated helper failed: %v", err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-privacy-recovery-worker" {
		if err := hostagent.RunPrivacyRecoveryWorker(os.Stdin, os.Stdout); err != nil {
			log.Fatalf("[privacy] recovery worker: %v", err)
		}
		return
	}
	serverURL := flag.String("server", envOr("XDESK_SERVER_URL", product.DefaultServerURL), "XDesk server base URL")
	serverPin := flag.String("server-cert-sha256", os.Getenv("XDESK_SERVER_CERT_SHA256"), "SHA-256 fingerprint of the trusted HTTPS server leaf certificate")
	token := flag.String("token", "", "Device credential (prefer XDESK_HOST_CREDENTIAL)")
	username := flag.String("username", envOr("XDESK_USERNAME", ""), "Account username")
	password := flag.String("password", envOr("XDESK_PASSWORD", ""), "Account password")
	deviceID := flag.String("id", envOr("XDESK_DEVICE_ID", ""), "Persistent device ID (optional)")
	deviceName := flag.String("name", envOr("XDESK_DEVICE_NAME", ""), "Device display name (optional)")
	fps := flag.Int("fps", 0, "Target capture FPS (0 = auto match display refresh rate up to 120)")
	bitrate := flag.Int("bitrate", product.CaptureBitrateKbps, "Target H.264 bitrate in kbps")
	testLauncher := flag.Bool("test-launcher", false, "Test one locally configured launch entry")
	launchers := flag.String("launchers", envOr("XDESK_LAUNCHERS", "[]"), "Local application and Steam allowlist (JSON)")
	confirm := flag.Bool("confirm-connections", envBool("XDESK_CONFIRM_CONNECTIONS"), "Require local approval for incoming connections")
	allowTerminal := flag.Bool("allow-terminal", false, "Allow a separate remote terminal session")
	disableFiles := flag.Bool("disable-files", false, "Disable remote file operations")
	lockOnDisconnect := flag.Bool("lock-on-disconnect", false, "Lock Windows workstation when last viewer disconnects")
	virtualDisplay := flag.Bool("virtual-display", false, "Create a virtual display on supported platforms")
	autoVirtual := flag.Bool("auto-virtual-display", false, "Create a virtual display only when no display is attached")
	virtualHz := flag.Int("virtual-hz", product.VirtualHz, "Preferred virtual display refresh rate (60 or 120)")
	virtualRes := flag.String("virtual-res", product.VirtualResolution, "Virtual display resolution WxH (e.g. 2560x1440, 3840x2160)")
	privacyScreen := flag.Bool("privacy-screen", false, "Mute local speakers while remote viewer is connected")
	ppid := flag.Int("ppid", 0, "Parent PID to monitor; exit automatically if parent dies")
	serviceInstall := flag.Bool("service-install", false, "Install and start Windows SYSTEM host service")
	serviceSync := flag.String("service-sync", "", "Reconcile a running Windows service after registration (restore or login)")
	serviceUninstall := flag.Bool("service-uninstall", false, "Stop and uninstall Windows SYSTEM host service")
	serviceRun := flag.Bool("service-run", false, "Run as Windows Service Control Manager entrypoint")
	serviceWorker := flag.Bool("service-worker", false, "Internal flag: run as SYSTEM session worker with UAC/Lock Screen desktop access")
	serviceCredential := flag.String("service-credential", "", "Internal reference to the Windows service credential")
	serviceStopEvent := flag.String("service-stop-event", "", "Internal Windows service worker shutdown event")
	forwardController := flag.String("port-forward-controller", "", "Run the local port forwarding controller using the specified rules file")
	forwardSettings := flag.String("port-forward-settings", "", "Desktop host settings file for port forwarding")
	validateForward := flag.Bool("port-forward-validate", false, "Validate port forwarding policy from standard input")
	gamepadCapability := flag.Bool("gamepad-capability", false, "Check this process's macOS virtual HID entitlement without creating a device")
	generateKey := flag.Bool("generate-endpoint-key", false, "Print a new endpoint pairing key and exit; keep it private")
	flag.Parse()
	if *generateKey {
		fmt.Println(endpointkey.Generate())
		return
	}
	endpointKey := os.Getenv("XDESK_ENDPOINT_KEY")
	_ = os.Unsetenv("XDESK_ENDPOINT_KEY")
	if *token == "" {
		if *forwardController != "" {
			*token = os.Getenv("XDESK_TOKEN")
		} else {
			*token = os.Getenv("XDESK_HOST_CREDENTIAL")
		}
	}
	otp := os.Getenv("XDESK_OTP")
	for _, key := range []string{"XDESK_USERNAME", "XDESK_PASSWORD", "XDESK_OTP", "XDESK_TOKEN", "XDESK_HOST_CREDENTIAL"} {
		_ = os.Unsetenv(key)
	}
	if *serviceCredential != "" && (*serviceRun || *serviceWorker) {
		value, err := hostagent.ReadWindowsServiceCredential(*serviceCredential)
		if err != nil {
			log.Fatalf("[service] credential: %v", err)
		}
		*token, endpointKey = hostagent.SplitServiceCredential(value)
	}
	if *gamepadCapability {
		result := "unavailable\n"
		if hostagent.VirtualGamepadEntitled() {
			result = "granted\n"
		}
		_, _ = io.WriteString(os.Stdout, result)
		return
	}
	if *validateForward {
		var settings portforward.Settings
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 64<<10)).Decode(&settings); err != nil {
			log.Fatal(err)
		}
		if _, err := portforward.Compile(settings); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *testLauncher {
		if err := hostagent.TestLocalLauncher(*launchers); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *serviceUninstall {
		if err := hostagent.UninstallWindowsService(); err != nil {
			log.Fatalf("[service] uninstall failed: %v", err)
		}
		return
	}
	if *serverPin != "" {
		if err := stream.SetPinnedServerTLS(*serverURL, *serverPin); err != nil {
			log.Fatalf("[tls] invalid -server-cert-sha256: %v", err)
		}
	}
	if *forwardController != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := portforward.RunController(ctx, *serverURL, *token, *forwardController, os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}

	// A previous SCM installation can exchange its legacy login once. Never
	// give account credentials to desktop children, installers or workers.
	if !*serviceRun && !endpointkey.Valid(endpointKey) {
		log.Fatal("missing or invalid XDESK_ENDPOINT_KEY")
	}
	if !*serviceRun && (*serviceWorker || *serviceInstall || *serviceSync != "" || *ppid > 0 || os.Getenv("XDESK_PARENT_PIPE") == "1" || *token != "") && !hostcredential.ForDevice(*token, *deviceID) {
		log.Fatal("[host] matching device credential and -id required")
	}
	if *serviceSync != "" {
		if *serviceSync != "login" && *serviceSync != "restore" {
			log.Fatal("[service] invalid sync mode")
		}
		exePath, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		if err = hostagent.SyncWindowsService(exePath, hostagent.ServiceBinding{
			Server: *serverURL, Token: *token, EndpointKey: endpointKey, DeviceID: *deviceID, SettingsPath: *forwardSettings,
			ServerPin: *serverPin, FreshLogin: *serviceSync == "login",
		}); err != nil {
			log.Fatalf("[service] sync failed: %v", err)
		}
		return
	}
	buildWorkerArgs := func() []string {
		args := []string{"-server", *serverURL}
		if *serverPin != "" {
			args = append(args, "-server-cert-sha256", *serverPin)
		}
		if *deviceID != "" && !*serviceRun {
			args = append(args, "-id", *deviceID)
		}
		if *deviceName != "" {
			args = append(args, "-name", *deviceName)
		}
		if *fps > 0 {
			args = append(args, "-fps", strconv.Itoa(*fps))
		}
		if *bitrate > 0 && *bitrate != product.CaptureBitrateKbps {
			args = append(args, "-bitrate", strconv.Itoa(*bitrate))
		}
		if *launchers != "[]" {
			args = append(args, "-launchers", *launchers)
		}
		if *forwardSettings != "" {
			args = append(args, "-port-forward-settings", *forwardSettings)
		}
		if *allowTerminal {
			args = append(args, "-allow-terminal")
		}
		if *disableFiles {
			args = append(args, "-disable-files")
		}
		if *lockOnDisconnect {
			args = append(args, "-lock-on-disconnect")
		}
		if *autoVirtual {
			args = append(args, "-auto-virtual-display")
		}
		if *virtualDisplay {
			args = append(args, "-virtual-display")
		}
		args = append(args, "-virtual-res", *virtualRes, "-virtual-hz", strconv.Itoa(*virtualHz))
		if *privacyScreen {
			args = append(args, "-privacy-screen")
		}
		return args
	}

	if *serviceInstall {
		exePath, err := os.Executable()
		if err != nil {
			log.Fatalf("[service] resolve executable failed: %v", err)
		}
		if err := hostagent.InstallWindowsService(exePath, buildWorkerArgs(), *token, endpointKey); err != nil {
			log.Fatalf("[service] install failed: %v", err)
		}
		return
	}
	if *serviceRun {
		hostagent.InitServiceLog()
		if err := hostagent.RunAsWindowsService(buildWorkerArgs(), *serverURL, *token, *forwardSettings, *deviceID, *serviceCredential); err != nil {
			log.Fatalf("[service] run failed: %v", err)
		}
		return
	}
	if *serviceWorker {
		hostagent.InitServiceLog()
		hostagent.EnableServiceInputDesktop(true)
	}

	if *token == "" && (*username == "" || *password == "") {
		log.Fatal("usage: xdesk-host -server http://your-server:8080 (-id <device> with XDESK_HOST_CREDENTIAL | -username <user> -password <pass>)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *serviceWorker {
		if err := hostagent.WatchServiceParent(stop, *serviceStopEvent); err != nil {
			log.Fatalf("[service] parent: %v", err)
		}
	}
	if runtime.GOOS == "darwin" && *ppid > 0 {
		// The desktop may disappear without waiting for this child. Leave a
		// grace period for native teardown, shorter than the ownership wait.
		go func() {
			<-ctx.Done()
			time.Sleep(4500 * time.Millisecond)
			log.Print("[host] shutdown deadline exceeded")
			os.Exit(1)
		}()
	}
	if os.Getenv("XDESK_PARENT_PIPE") == "1" {
		go func() { var b [1]byte; _, _ = os.Stdin.Read(b[:]); stop() }()
	}

	if *ppid > 0 {
		if err := watchParent(ctx, *ppid, stop); err != nil {
			log.Fatalf("[host] parent process %d: %v", *ppid, err)
		}
	}

	vw, vh := virtualDimensions(*virtualRes)

	var forwardHost *portforward.Host
	if *forwardSettings != "" {
		forwardHost = portforward.WatchSettings(ctx, *forwardSettings)
	}
	agent := hostagent.NewAgent(hostagent.Config{
		EndpointKey:          endpointKey,
		PortForward:          forwardHost,
		SessionSettings:      *forwardSettings,
		ServerURL:            *serverURL,
		Token:                *token,
		Username:             *username,
		Password:             *password,
		FactorCode:           otp,
		DeviceID:             *deviceID,
		DeviceName:           *deviceName,
		FPS:                  *fps,
		BitrateKbps:          *bitrate,
		Launchers:            *launchers,
		AllowTerminal:        *allowTerminal,
		ConfirmConnections:   *confirm,
		DisableFiles:         *disableFiles,
		LockOnDisconnect:     *lockOnDisconnect,
		VirtualDisplay:       *virtualDisplay,
		AutoVirtualDisplay:   *autoVirtual,
		VirtualDisplayHz:     *virtualHz,
		VirtualDisplayWidth:  vw,
		VirtualDisplayHeight: vh,
		PrivacyScreen:        *privacyScreen,
	})

	*token, *username, *password, otp = "", "", "", ""
	release, err := acquireHost(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Fatalf("[host] acquire ownership: %v", err)
		}
		return
	}
	defer release()
	hostagent.EnablePrivacyRecovery()
	hostagent.RunWithDisplayEvents(func() {
		if err := agent.Run(ctx); err != nil && ctx.Err() == nil {
			log.Fatalf("host agent exited with error: %v", err)
		}
	})
}

func virtualDimensions(value string) (int, int) {
	width, height, ok := strings.Cut(strings.ToLower(strings.TrimSpace(value)), "x")
	w, wErr := strconv.Atoi(width)
	h, hErr := strconv.Atoi(height)
	if ok && wErr == nil && hErr == nil && w >= 640 && w <= 7680 && h >= 480 && h <= 4320 {
		return w, h
	}
	return product.VirtualWidth, product.VirtualHeight
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func envBool(k string) bool {
	v := strings.TrimSpace(os.Getenv(k))
	return v == "1" || strings.EqualFold(v, "true")
}
