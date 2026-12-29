//go:build windows

package winservice

import (
	"fmt"
	"os"
	"strings"
	"time"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/hostagent/hostlang"
	"xdesk/server/internal/hostcredential"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func waitServiceState(s *mgr.Service, target svc.State) error {
	for i := 0; i < 75; i++ {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == target {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf(hostlang.Text("等待系统服务状态 %d 超时", "Timed out waiting for service state %d"), target)
}

func setServiceCommand(s *mgr.Service, cmd string) error {
	ptr, err := windows.UTF16PtrFromString(cmd)
	if err != nil {
		return err
	}
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE, ptr, nil, nil, nil, nil, nil, nil)
}

func startWindowsService(s *mgr.Service) error {
	if err := s.Start(); err != nil {
		return err
	}
	return waitServiceState(s, svc.Running)
}

func Install(exePath string, workerArgs []string, token, key string) error {
	if !endpointkey.Valid(key) {
		return errServiceBinding
	}
	args := append([]string{"-service-run"}, workerArgs...)
	fields, err := serviceCommandFields(args)
	if err != nil || fields["-token"] != 0 || fields["-service-credential"] != 0 || fields["-id"] == 0 ||
		fields["-account-access"] == 0 || fields["-port-forward-settings"] == 0 || fields["-server"] == 0 ||
		!ApprovedAccount(args[fields["-port-forward-settings"]], args[fields["-server"]], hostcredential.DeviceOwner(token, args[fields["-id"]])) {
		return errServiceBinding
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return elevateServiceChange(exePath, serviceElevationRequest{Args: workerArgs, Token: token, EndpointKey: key})
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf(hostlang.Text("请以管理员权限运行 XDesk: %w", "Run XDesk as administrator: %w"), err)
	}
	defer m.Disconnect()
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return err
	}
	defer unlock()
	ref, err := createServiceCredential(packServiceCredential(token, key))
	if err != nil {
		return err
	}
	args = append([]string{"-service-run", "-service-credential", ref}, workerArgs...)
	existing, err := m.OpenService(Name)
	if err == windows.ERROR_SERVICE_DOES_NOT_EXIST {
		s, err := m.CreateService(Name, exePath, mgr.Config{DisplayName: "XDesk Remote Desktop Host", Description: hostlang.Text("XDesk 远程桌面后台服务（支持 UAC 安全桌面与锁屏交互）", "XDesk remote desktop service (UAC and lock screen support)"), StartType: mgr.StartAutomatic}, args...)
		if err != nil {
			removeServiceCredential(ref)
			return err
		}
		defer s.Close()
		if err = startWindowsService(s); err != nil {
			if s.Delete() == nil {
				removeServiceCredential(ref)
			}
		}
		return err
	}
	if err != nil {
		removeServiceCredential(ref)
		return err
	}
	defer existing.Close()
	old, err := existing.Config()
	if err != nil {
		removeServiceCredential(ref)
		return err
	}
	cmd := windows.ComposeCommandLine(append([]string{exePath}, args...))
	return applyWindowsServiceCredential(existing, old.BinaryPathName, cmd, ref, false)
}

func commandCredential(command string) string {
	argv, err := windows.DecomposeCommandLine(command)
	if err != nil || len(argv) < 2 {
		return ""
	}
	fields, err := serviceCommandFields(argv[1:])
	if index := fields["-service-credential"]; err == nil && index != 0 {
		return argv[1+index]
	}
	return ""
}

func applyWindowsServiceCredential(s *mgr.Service, old, next, newRef string, syncOnly bool) error {
	err := applyWindowsServiceCommand(s, old, next, syncOnly)
	if err == nil {
		if oldRef := commandCredential(old); oldRef != commandCredential(next) {
			removeServiceCredential(oldRef)
		}
	} else if newRef != "" {
		// If rollback itself failed, the SCM may still refer to the new file.
		if config, configErr := s.Config(); configErr == nil && commandCredential(config.BinaryPathName) != newRef {
			removeServiceCredential(newRef)
		}
	}
	return err
}

func Sync(exePath string, binding Binding) error {
	if !binding.AccountAccess || !endpointkey.Valid(binding.EndpointKey) ||
		!ApprovedAccount(binding.SettingsPath, binding.Server, hostcredential.DeviceOwner(binding.Token, binding.DeviceID)) {
		return errServiceBinding
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return err
	}
	defer unlock()
	s, err := m.OpenService(Name)
	if err != nil {
		return err
	}
	defer s.Close()
	old, err := s.Config()
	if err != nil {
		return err
	}
	argv, err := windows.DecomposeCommandLine(old.BinaryPathName)
	if err != nil || len(argv) < 2 || !strings.EqualFold(argv[0], exePath) {
		return errServiceBinding
	}
	scope := serviceAccountIdentityPath(binding.Server, binding.Token, binding.SettingsPath)
	legacyScope := serviceIdentityPath(binding.Server, binding.Token, binding.SettingsPath)
	if binding.DeviceID == "" || readBoundServiceDeviceID(scope, legacyScope, "") != binding.DeviceID {
		return errServiceBinding
	}
	var newRef string
	next, err := binding.syncArgs(argv[1:], readServiceCredential, func(token string) (string, error) {
		var err error
		newRef, err = createServiceCredential(token)
		return newRef, err
	})
	if err != nil || next == nil {
		return err
	}
	cmd := windows.ComposeCommandLine(append([]string{exePath}, next...))
	return applyWindowsServiceCredential(s, old.BinaryPathName, cmd, newRef, true)
}

func applyWindowsServiceCommand(existing *mgr.Service, oldCommand, cmd string, syncOnly bool) error {
	if syncOnly {
		latest, err := existing.Config()
		if err != nil || latest.BinaryPathName != oldCommand || latest.StartType == mgr.StartDisabled {
			return errServiceBinding
		}
	}
	st, err := existing.Query()
	if err != nil {
		return err
	}
	running := st.State == svc.Running
	if syncOnly && !running {
		return errServiceBinding
	}
	if running {
		if _, err = existing.Control(svc.Stop); err != nil {
			return err
		}
		if err = waitServiceState(existing, svc.Stopped); err != nil {
			return err
		}
	} else if st.State != svc.Stopped {
		return fmt.Errorf("%s", hostlang.Text("服务正在切换状态，请稍后重试", "Service state changing. Try again shortly"))
	}
	if err = setServiceCommand(existing, cmd); err == nil {
		err = startWindowsService(existing)
	}
	if err == nil {
		return nil
	}
	// Restore the exact SCM command line, including previously active permissions.
	if restore := setServiceCommand(existing, oldCommand); restore != nil {
		return fmt.Errorf(hostlang.Text("应用失败，恢复原配置失败: %w", "Apply and rollback failed: %w"), restore)
	}
	if running {
		if status, e := existing.Query(); e == nil && status.State != svc.Stopped {
			_, _ = existing.Control(svc.Stop)
			if e = waitServiceState(existing, svc.Stopped); e != nil {
				return fmt.Errorf(hostlang.Text("已恢复配置，请手动重启服务: %w", "Configuration restored. Restart the service manually: %w"), e)
			}
		}
		if e := startWindowsService(existing); e != nil {
			return fmt.Errorf(hostlang.Text("已恢复配置，启动原服务失败: %w", "Configuration restored but service failed to start: %w"), e)
		}
	}
	return fmt.Errorf(hostlang.Text("已恢复原服务配置: %w", "Previous service configuration restored: %w"), err)
}

func Uninstall() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		exePath, err := os.Executable()
		if err != nil {
			return err
		}
		return elevateServiceChange(exePath, serviceElevationRequest{Uninstall: true})
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf(hostlang.Text("连接 Windows 服务管理器失败（请以管理员权限运行）: %w", "Cannot connect to Windows Service Manager. Run as administrator: %w"), err)
	}
	defer m.Disconnect()
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return err
	}
	defer unlock()

	s, err := m.OpenService(Name)
	if err != nil {
		return nil
	}
	defer s.Close()

	config, _ := s.Config()
	_, _ = s.Control(svc.Stop)
	for i := 0; i < 25; i++ {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf(hostlang.Text("卸载 Windows 服务失败: %w", "Could not remove Windows service: %w"), err)
	}
	removeServiceCredential(commandCredential(config.BinaryPathName))
	return nil
}
