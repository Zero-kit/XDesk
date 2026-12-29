//go:build !windows

package hostagent

import "errors"

const WindowsServiceName = "XDeskHostService"

func InitServiceLog() {}

func captureEncoderPreference(_ string) string { return "" }

func EnableServiceInputDesktop(_ bool) {}

func activeUserHomeDir() string { return "" }

func canSendCtrlAltDel() bool { return false }

func SendCtrlAltDel() bool { return false }

func InstallWindowsService(_ string, _ []string, _ string) error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func SyncWindowsService(_ string, _ ServiceBinding) error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func UninstallWindowsService() error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func RunAsWindowsService(_ []string, _, _, _, _, _ string) error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func ReadWindowsServiceCredential(_ string) (string, error) {
	return "", errors.New("service credentials require Windows")
}

func WatchServiceParent(_ func(), _ string) error { return nil }

func RunWindowsServiceElevationWorker(_ string) error {
	return errors.New("service elevation requires Windows")
}
