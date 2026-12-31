package hostagent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/consent"
	"xdesk/server/internal/hostagent/gamepad"
	"xdesk/server/internal/hostagent/hostlang"
	"xdesk/server/internal/hostagent/hostnet"
	hostinput "xdesk/server/internal/hostagent/input"
	"xdesk/server/internal/hostagent/retry"
	"xdesk/server/internal/hostcredential"
	"xdesk/server/internal/portforward"
	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
)

const Version = product.Version

type Config struct {
	EndpointKey          string
	AccountAccess        bool
	ConfirmConnections   bool
	PortForward          *portforward.Host
	SessionSettings      string
	Launchers            string
	ServerURL            string
	Token                string
	Username             string
	Password             string
	FactorCode           string
	DeviceID             string
	DeviceName           string
	FPS                  int
	BitrateKbps          int
	AllowTerminal        bool
	DisableFiles         bool
	LockOnDisconnect     bool
	VirtualDisplay       bool
	AutoVirtualDisplay   bool
	VirtualDisplayHz     int
	VirtualDisplayWidth  int
	VirtualDisplayHeight int
	PrivacyScreen        bool
}

type Agent struct {
	consentGate   consent.Gate
	extension     extensionManager
	captures      capture.Lifetime
	displayPower  displayPower
	displayRoute  sync.RWMutex
	gpu           capture.Pool
	codecs        atomic.Uint32
	inputs        heldInputs
	typedText     hostinput.TextQueue
	gamepads      gamepad.Router
	cfg           Config
	token         string
	ice           hostnet.ICECache
	wsMu          sync.Mutex
	ws            *websocket.Conn
	wsPrivacy     bool // last value sent on ws, protected by wsMu
	privacyQueued atomic.Bool
	peersMu       sync.Mutex
	peers         map[string]*peerSlot
	hadPeer       bool
	powerPending  bool // protected by peersMu
	lockTimer     *time.Timer
	outputMu      sync.Mutex
	mute          localMute
	privacyActive atomic.Bool
	previewBusy   atomic.Bool
	previewMu     sync.Mutex
	previewCancel context.CancelFunc
}

func NewAgent(cfg Config) *Agent {
	cfg.ServerURL = strings.TrimRight(cfg.ServerURL, "/")
	if cfg.BitrateKbps <= 0 {
		cfg.BitrateKbps = product.CaptureBitrateKbps
	}
	if cfg.DeviceName == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "XDesk-Host"
		}
		cfg.DeviceName = host
	}
	if cfg.DeviceID == "" {
		buf := make([]byte, 4)
		_, _ = rand.Read(buf)
		cfg.DeviceID = "host_" + sanitizeID(cfg.DeviceName) + "_" + hex.EncodeToString(buf)
	}
	a := &Agent{
		cfg:    cfg,
		inputs: heldInputs{send: heldControl.inject},
		peers:  make(map[string]*peerSlot),
	}
	a.gamepads.Open = a.openGamepad
	if !cfg.PrivacyScreen && os.Getenv("XDESK_KEEP_DISPLAY_ON") != "0" {
		a.displayPower.request = platformDisplayRequest
	}
	return a
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func (a *Agent) Run(ctx context.Context) error {
	a.token = strings.TrimSpace(a.cfg.Token)
	if !a.accountAccessAllowed() {
		return errors.New("local account access approval required")
	}
	if a.cfg.Token != "" && !hostcredential.ForDevice(a.token, a.cfg.DeviceID) {
		return errors.New("matching device credential required")
	}
	stopLocal := a.startSessionMonitor()
	defer stopLocal()
	gamepad.SetRumbleHandler(a.gamepads.Rumble)
	defer func() {
		gamepad.SetRumbleHandler(nil)
		a.gamepads.CloseAll()
		gamepad.ReleaseAll()
	}()
	privacyOwner.Store(a)
	defer func() {
		a.peersMu.Lock()
		a.cancelPendingLockLocked()
		a.peersMu.Unlock()
		privacyOwner.CompareAndSwap(a, nil)
		a.restoreOutput()
	}()
	stopDisplays := a.watchDisplays(ctx)
	defer stopDisplays()
	bootstrap := a.cfg.Token == ""
	if bootstrap {
		if err := retry.Startup(ctx, "login", a.login); err != nil {
			return fmt.Errorf("login: %w", err)
		}
	}
	a.cfg.Token, a.cfg.Username, a.cfg.Password, a.cfg.FactorCode = "", "", "", ""
	if err := retry.Startup(ctx, "register device", a.registerDevice); err != nil {
		return fmt.Errorf("register device: %w", err)
	}
	if bootstrap {
		var err error
		a.token, err = EnrollHost(ctx, a.cfg.ServerURL, a.cfg.DeviceID, a.token)
		if err != nil {
			return fmt.Errorf("enroll host: %w", err)
		}
	}
	a.ice.StartBackgroundRefresh(ctx, a.cfg.ServerURL, a.token)
	log.Printf("[host] registered device id=%s name=%s (%s)", a.cfg.DeviceID, a.cfg.DeviceName, runtime.GOOS)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := a.runWebSocketLoop(ctx)
		if errors.Is(err, stream.ErrProtocolMismatch) {
			return err
		}
		var hint time.Duration
		var response *stream.SignalingHTTPError
		if errors.As(err, &response) {
			hint = response.RetryAfter
		}
		delay := retry.Delay(3*time.Second, hint)
		if err != nil && ctx.Err() == nil {
			log.Printf("[host] ws disconnected: %v (reconnecting in %s)", err, delay)
		}
		if !retry.Wait(ctx, delay) {
			return ctx.Err()
		}
	}
}

func (a *Agent) login(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{
		"username":    a.cfg.Username,
		"password":    a.cfg.Password,
		"code":        a.cfg.FactorCode,
		"device_name": a.cfg.DeviceName + hostlang.Text(" (被控端)", " (Host)"),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.ServerURL+"/api/auth/login", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := stream.APIClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct {
		Token string `json:"token"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK || out.Token == "" {
		return &retry.HTTPError{RetryAfter: stream.RetryAfter(resp), Status: resp.StatusCode, Detail: out.Error}
	}
	a.token = out.Token
	return nil
}

func screenResolution() string {
	w, h := PrimaryScreenInfo()
	if w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf("%dx%d", w, h)
}

// Record actual encoder startup once per capture generation. Listing
// installed drivers alone cannot prove that a stream can be encoded.
// Reconnects and heartbeats never open a probe encoder or capture the screen.
var deviceCodecs = [...]struct{ id, label string }{{codecH264, "H.264"}, {codecHEVC, "H.265"}, {codecAV1, "AV1"}}

func (a *Agent) recordCodec(codec string) {
	for i, c := range deviceCodecs {
		if codec == c.id {
			a.codecs.Or(1 << i)
			return
		}
	}
}

func (a *Agent) confirmedCodecs() string {
	mask := a.codecs.Load()
	var names []string
	for i, c := range deviceCodecs {
		if mask&(1<<i) != 0 {
			names = append(names, c.label)
		}
	}
	return strings.Join(names, ",")
}

func (a *Agent) registerDevice(ctx context.Context) error {
	hz := PrimaryRefreshRate()
	lanIP := hostnet.LocalLANIP()
	body, _ := json.Marshal(map[string]any{
		"id":           a.cfg.DeviceID,
		"name":         a.cfg.DeviceName,
		"os":           runtime.GOOS + " " + runtime.GOARCH,
		"gpu":          displayGPU(),
		"codecs":       a.confirmedCodecs(),
		"resolution":   screenResolution(),
		"refresh_rate": hz,
		"lan_ip":       lanIP,
		"mac_address":  hostnet.LocalMACAddress(lanIP),
		"version":      Version,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.ServerURL+"/api/devices/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := stream.APIClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &retry.HTTPError{RetryAfter: stream.RetryAfter(resp), Status: resp.StatusCode}
	}
	return nil
}

func (a *Agent) sendCtrlJSON(ps *peerSession, payload []byte) {
	reliable := ps.headless || stream.IsFileControl(payload)
	ps.sendControl(ps.rootCtx, payload, false, reliable)
}

// Downloads pass their own child context so cancelling a blocked send does
// not tear down the desktop. Other callers use the session context.
