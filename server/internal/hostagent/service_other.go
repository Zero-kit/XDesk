//go:build !windows

package hostagent

import "errors"

const WindowsServiceName = "XDeskHostService"

func InitServiceLog() {}

func EnableServiceInputDesktop(_ bool) {}

func activeUserHomeDir() string { return "" }

func SendCtrlAltDel() bool { return false }

func InstallWindowsService(_ string, _ []string) error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func RefreshWindowsServicePortForward(_, _, _ string) error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func UninstallWindowsService() error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func RunAsWindowsService(_ []string) error {
	return errors.New(hostText("仅 Windows 支持系统服务模式", "Service mode requires Windows"))
}

func WatchServiceParent(stop func()) error { return nil }
