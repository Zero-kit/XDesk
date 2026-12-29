//go:build !windows

package winservice

import (
	"errors"
	"io"
	"os"

	"xdesk/server/internal/hostagent/hostlang"
)

func InitLog() {}

func readServiceSetting(path, previous string, decode func(io.Reader, string) string) string {
	file, err := os.Open(path)
	if err != nil {
		return previous
	}
	defer file.Close()
	return decode(file, previous)
}

func EncoderPreference(_ string) string { return "" }

func SetWorkerMode(_ bool) bool { return false }

func CanSendCtrlAltDel() bool { return false }

func SendCtrlAltDel() bool { return false }

func Install(_ string, _ []string, _, _ string) error {
	return errors.New(hostlang.Text("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func Sync(_ string, _ Binding) error {
	return errors.New(hostlang.Text("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func Uninstall() error {
	return errors.New(hostlang.Text("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func Run(_ []string, _ Binding, _ string) error {
	return errors.New(hostlang.Text("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func ReadCredential(_ string) (string, error) {
	return "", errors.New("service credentials require Windows")
}

func WatchParent(_ func(), _ string) error { return nil }

func RunElevationWorker(_ string) error {
	return errors.New("service elevation requires Windows")
}
