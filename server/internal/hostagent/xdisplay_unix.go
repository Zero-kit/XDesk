//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
)

type displayProbe struct {
	display string
	done    chan struct{}
	info    DisplayInfo
}

var xDisplayQuery struct {
	sync.Mutex
	probe *displayProbe
}
var xDisplay = queryXDisplay

// XGB does not expose a deadline during its initial handshake. Bound the
// caller's wait and share an outstanding probe if Xorg stops responding.
func queryXDisplay() DisplayInfo {
	display := os.Getenv("DISPLAY")
	if display == "" {
		return DisplayInfo{}
	}
	xDisplayQuery.Lock()
	probe := xDisplayQuery.probe
	if probe == nil {
		probe = &displayProbe{display: display, done: make(chan struct{})}
		xDisplayQuery.probe = probe
		go func() {
			probe.info = readXDisplay(display)
			xDisplayQuery.Lock()
			close(probe.done)
			xDisplayQuery.probe = nil
			xDisplayQuery.Unlock()
		}()
	}
	xDisplayQuery.Unlock()
	if probe.display != display {
		return DisplayInfo{}
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-probe.done:
		return probe.info
	case <-timer.C:
		return DisplayInfo{}
	}
}

func readXDisplay(display string) DisplayInfo {
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return DisplayInfo{}
	}
	defer conn.Close()
	setup := xproto.Setup(conn)
	if conn.DefaultScreen >= len(setup.Roots) || randr.Init(conn) != nil {
		return DisplayInfo{}
	}
	root := setup.DefaultScreen(conn).Root
	version, err := randr.QueryVersion(conn, 1, 3).Reply()
	if err != nil || version == nil || version.MajorVersion < 1 {
		return DisplayInfo{}
	}
	var outputs []randr.Output
	var modes []randr.ModeInfo
	var timestamp xproto.Timestamp
	var primary randr.Output
	if version.MajorVersion > 1 || version.MinorVersion >= 3 {
		resources := randr.GetScreenResourcesCurrent(conn, root)
		preferred := randr.GetOutputPrimary(conn, root)
		if reply, err := resources.Reply(); err == nil && reply != nil {
			outputs, modes, timestamp = reply.Outputs, reply.Modes, reply.ConfigTimestamp
		}
		if reply, err := preferred.Reply(); err == nil && reply != nil {
			primary = reply.Output
		}
	} else if version.MinorVersion == 2 {
		if reply, err := randr.GetScreenResources(conn, root).Reply(); err == nil && reply != nil {
			outputs, modes, timestamp = reply.Outputs, reply.Modes, reply.ConfigTimestamp
		}
	}
	if primary != 0 {
		if info := readXOutput(conn, primary, timestamp, modes); info.Width > 0 {
			info.IsMain = true
			return info
		}
	}
	for _, output := range outputs {
		if output != primary {
			if info := readXOutput(conn, output, timestamp, modes); info.Width > 0 {
				return info
			}
		}
	}
	return DisplayInfo{}
}

func readXOutput(conn *xgb.Conn, output randr.Output, timestamp xproto.Timestamp, modes []randr.ModeInfo) DisplayInfo {
	info, err := randr.GetOutputInfo(conn, output, timestamp).Reply()
	if err != nil || info == nil || info.Status != randr.SetConfigSuccess ||
		info.Connection != randr.ConnectionConnected || info.Crtc == 0 {
		return DisplayInfo{}
	}
	crtc, err := randr.GetCrtcInfo(conn, info.Crtc, timestamp).Reply()
	if err != nil || crtc == nil || crtc.Status != randr.SetConfigSuccess || crtc.Mode == 0 {
		return DisplayInfo{}
	}
	result := DisplayInfo{ID: 1, Name: string(info.Name), Width: int(crtc.Width), Height: int(crtc.Height)}
	name := strings.ToUpper(result.Name)
	for _, prefix := range []string{"VIRTUAL", "HEADLESS", "VKMS", "DUMMY"} {
		result.IsVirtual = result.IsVirtual || strings.HasPrefix(name, prefix)
	}
	for _, mode := range modes {
		if randr.Mode(mode.Id) == crtc.Mode {
			result.RefreshRate = xModeRefreshRate(mode)
			break
		}
	}
	return result
}

func xModeRefreshRate(mode randr.ModeInfo) int {
	if mode.Htotal == 0 || mode.Vtotal == 0 {
		return 0
	}
	hz := float64(mode.DotClock) / (float64(mode.Htotal) * float64(mode.Vtotal))
	if mode.ModeFlags&randr.ModeFlagDoubleScan != 0 {
		hz /= 2
	}
	if mode.ModeFlags&randr.ModeFlagInterlace != 0 {
		hz *= 2
	}
	return int(math.Round(hz))
}
