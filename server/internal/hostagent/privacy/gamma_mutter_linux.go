package privacy

import (
	"context"
	"fmt"
	"strconv"

	"github.com/godbus/dbus/v5"
)

const mutterConfig = "org.gnome.Mutter.DisplayConfig"
const mutterPath = "/org/gnome/Mutter/DisplayConfig"

func mutterGamma(ctx context.Context, mode string, undo privacyUndo) (map[string]gammaTable, error) {
	bus, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer bus.Close()
	obj := bus.Object(mutterConfig, mutterPath)
	call := func(name string, args ...any) *dbus.Call {
		return obj.CallWithContext(ctx, mutterConfig+"."+name, 0, args...)
	}
	res := call("GetResources")
	if res.Err != nil {
		return nil, res.Err
	}
	if len(res.Body) < 2 {
		return nil, fmt.Errorf("missing Mutter resources")
	}
	serial, ok := res.Body[0].(uint32)
	rows, valid := res.Body[1].([][]any)
	if !ok || !valid {
		return nil, fmt.Errorf("invalid Mutter resources")
	}
	targets := make(map[string]gammaTarget)
	for _, row := range rows {
		// Only the fixed prefix of the CRTC tuple is needed.
		if len(row) < 7 {
			return nil, fmt.Errorf("short Mutter CRTC record")
		}
		id, a := row[0].(uint32)
		winsys, b := row[1].(int64)
		width, c := row[4].(int32)
		height, d := row[5].(int32)
		current, e := row[6].(int32)
		if !a || !b || !c || !d || !e {
			return nil, fmt.Errorf("invalid Mutter CRTC record")
		}
		if width <= 0 || height <= 0 || current < 0 {
			continue
		}
		key := strconv.FormatInt(winsys, 10)
		if _, exists := targets[key]; exists {
			return nil, fmt.Errorf("ambiguous Mutter CRTC %s", key)
		}
		targets[key] = gammaTarget{
			read: func() (gammaTable, error) {
				lut := make(gammaTable, 3)
				err := call("GetCrtcGamma", serial, id).Store(&lut[0], &lut[1], &lut[2])
				return lut, err
			},
			write: func(t gammaTable) error {
				return call("SetCrtcGamma", serial, id, t[0], t[1], t[2]).Err
			},
		}
	}
	return operateGamma(ctx, targets, mode, undo)
}
