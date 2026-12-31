package privacy

import (
	"os"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

// Match Mutter's a(uxiiiiiuaua{sv}) wire type, including unused tail fields.
type testCRTC struct {
	ID               uint32
	WinID            int64
	X, Y, W, H, Mode int32
	Transform        uint32
	Transforms       []uint32
	Props            map[string]dbus.Variant
}

type testMutter struct {
	sync.Mutex
	table gammaTable
}

func (*testMutter) GetResources() (uint32, []testCRTC, *dbus.Error) {
	return 5, []testCRTC{{ID: 3, WinID: 77, W: 800, H: 600}, {ID: 4, WinID: 78, Mode: -1}}, nil
}
func (m *testMutter) GetCrtcGamma(serial, id uint32) ([]uint16, []uint16, []uint16, *dbus.Error) {
	m.Lock()
	defer m.Unlock()
	if serial != 5 || id != 3 {
		return nil, nil, nil, dbus.NewError("org.example.Invalid", nil)
	}
	return m.table[0], m.table[1], m.table[2], nil
}
func (m *testMutter) SetCrtcGamma(serial, id uint32, r, g, b []uint16) *dbus.Error {
	m.Lock()
	defer m.Unlock()
	if serial != 5 || id != 3 {
		return dbus.NewError("org.example.Invalid", nil)
	}
	m.table = gammaTable{r, g, b}
	return nil
}

func TestMutterPrivateBus(t *testing.T) {
	if os.Getenv("XDESK_TEST_PRIVATE_BUS") != "1" {
		t.Skip("run on isolated dbus-run-session")
	}
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	original := gammaTable{{1, 2}, {3, 4}, {5, 6}}
	mock := &testMutter{table: original}
	if err := bus.Export(mock, mutterPath, mutterConfig); err != nil {
		t.Fatal(err)
	}
	if status, err := bus.RequestName(mutterConfig, dbus.NameFlagDoNotQueue); err != nil || status != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(status, err)
	}
	tables, err := runMutterGamma("snapshot", privacyUndo{})
	if err != nil || len(tables) != 1 || !tables["77"].equal(original) {
		t.Fatal(tables, err)
	}
	undo := privacyUndo{Kind: "mutter-display", Target: "77", Value: "[[1,2],[3,4],[5,6]]"}
	if _, err := runMutterGamma("blackout", undo); err != nil {
		t.Fatal(err)
	}
	if err := applyPrivacyUndo(undo); err != nil {
		t.Fatal(err)
	}
	tables, err = runMutterGamma("snapshot", privacyUndo{})
	if err != nil || !tables["77"].equal(original) {
		t.Fatal("failed restore", err)
	}
}
