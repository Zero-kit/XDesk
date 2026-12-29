package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/hostagent"
	"xdesk/server/internal/hostagent/privacy"
	"xdesk/server/internal/hostagent/winservice"
	"xdesk/server/internal/hostcredential"
	"xdesk/server/internal/portforward"
	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"
)

func init() {
	if runtime.GOOS == "darwin" {
		runtime.LockOSThread()
	}
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "-service-elevation-worker" {
		if err := winservice.RunElevationWorker(os.Args[2]); err != nil {
			log.Fatalf("[service] elevated helper failed: %v", err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-privacy-recovery-worker" {
		if err := privacy.RunRecoveryWorker(os.Stdin, os.Stdout); err != nil {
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
	accountAccess := flag.Bool("account-access", false, "Allow devices signed in to this account to control this host")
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
	flag.Parse()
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
	if *accountAccess && *serviceCredential != "" && (*serviceRun || *serviceWorker) {
		value, err := winservice.ReadCredential(*serviceCredential)
		if err != nil {
			log.Fatalf("[service] credential: %v", err)
		}
		*token, endpointKey = winservice.SplitCredential(value)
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
		if err := winservice.Uninstall(); err != nil {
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

	// Old SCM commands must still report Running while waiting for local
	// approval and a new credential. Only the service manager gets this exception.
	if !*serviceRun {
		managed := *serviceWorker || *serviceInstall || *serviceSync != "" || *ppid > 0 || os.Getenv("XDESK_PARENT_PIPE") == "1"
		if managed && !filepath.IsAbs(*forwardSettings) {
			log.Fatal("[host] desktop settings path required")
		}
		if (managed || *token != "") && !hostcredential.ForDevice(*token, *deviceID) {
			log.Fatal("[host] matching device credential and -id required")
		}
		var err error
		endpointKey, err = hostAccessKey(*accountAccess, managed, endpointKey)
		if err != nil {
			log.Fatal(err)
		}
	}
	serviceBinding := winservice.Binding{
		Server: *serverURL, Token: *token, EndpointKey: endpointKey, DeviceID: *deviceID, SettingsPath: *forwardSettings,
		ServerPin: *serverPin, AccountAccess: *accountAccess, FreshLogin: *serviceSync == "login",
	}
	if *serviceSync != "" {
		if *serviceSync != "login" && *serviceSync != "restore" {
			log.Fatal("[service] invalid sync mode")
		}
		exePath, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		if err = winservice.Sync(exePath, serviceBinding); err != nil {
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
		if *accountAccess {
			args = append(args, "-account-access")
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
		if err := winservice.Install(exePath, buildWorkerArgs(), *token, endpointKey); err != nil {
			log.Fatalf("[service] install failed: %v", err)
		}
		return
	}
	if *serviceRun {
		winservice.InitLog()
		if err := winservice.Run(buildWorkerArgs(), serviceBinding, *serviceCredential); err != nil {
			log.Fatalf("[service] run failed: %v", err)
		}
		return
	}
	if *serviceWorker {
		winservice.InitLog()
		winservice.SetWorkerMode(true)
	}

	if *token == "" && (*username == "" || *password == "") {
		log.Fatal("usage: xdesk-host --account-access -server https://your-server:8080 (-id <device> with XDESK_HOST_CREDENTIAL | -username <user> -password <pass>)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *serviceWorker {
		if err := winservice.WatchParent(stop, *serviceStopEvent); err != nil {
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
		AccountAccess:        *accountAccess,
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
	privacy.EnableRecovery()
	hostagent.RunWithDisplayEvents(func() {
		if err := agent.Run(ctx); err != nil && ctx.Err() == nil {
			log.Fatalf("host agent exited with error: %v", err)
		}
	})
}

// A standalone host uses a fresh, process-local key even if a previous
// installation left a manually shared key in its environment. Desktop hosts
// need their locally provisioned key for scoped assistance and service sync.
func hostAccessKey(approved, managed bool, provided string) (string, error) {
	if !approved {
		return "", errors.New("[host] remote control requires explicit --account-access approval")
	}
	if !managed {
		return endpointkey.Generate(), nil
	}
	if !endpointkey.Valid(provided) {
		return "", errors.New("[host] missing or invalid desktop access credential")
	}
	return provided, nil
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
