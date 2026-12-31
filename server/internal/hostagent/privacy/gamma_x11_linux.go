package privacy

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
)

func x11Gamma(ctx context.Context, mode string, undo privacyUndo) (map[string]gammaTable, error) {
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := randr.Init(conn); err != nil {
		return nil, err
	}
	setup := xproto.Setup(conn)
	if conn.DefaultScreen >= len(setup.Roots) {
		return nil, fmt.Errorf("invalid screen for %s", display)
	}
	root := setup.DefaultScreen(conn).Root
	res, err := randr.GetScreenResources(conn, root).Reply()
	if err != nil || res == nil {
		return nil, fmt.Errorf("X11 screen resources: %v", err)
	}
	targets := make(map[string]gammaTarget)
	for _, id := range res.Crtcs {
		info, err := randr.GetCrtcInfo(conn, id, res.ConfigTimestamp).Reply()
		if err != nil || info == nil || info.Status != randr.SetConfigSuccess {
			return nil, fmt.Errorf("X11 CRTC %d changed: %v", id, err)
		}
		if info.Mode == 0 || len(info.Outputs) == 0 {
			continue
		}
		// One LUT per CRTC, even for cloned monitors. Do not restore it onto a
		// different output after hotplug or a configuration change.
		slices.Sort(info.Outputs)
		key := fmt.Sprintf("%d/%v", id, info.Outputs)
		targets[key] = gammaTarget{
			read: func() (gammaTable, error) {
				lut, err := randr.GetCrtcGamma(conn, id).Reply()
				if err != nil || lut == nil {
					return nil, fmt.Errorf("X11 CRTC %d gamma: %v", id, err)
				}
				return gammaTable{lut.Red, lut.Green, lut.Blue}, nil
			},
			write: func(t gammaTable) error {
				if len(t[0]) > 65535 {
					return fmt.Errorf("X11 gamma table too large")
				}
				return randr.SetCrtcGammaChecked(conn, id, uint16(len(t[0])), t[0], t[1], t[2]).Check()
			},
		}
	}
	return operateGamma(ctx, targets, mode, undo)
}
