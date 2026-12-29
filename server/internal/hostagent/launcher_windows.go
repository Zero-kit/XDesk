package hostagent

import (
	"path/filepath"
	"unsafe"

	"xdesk/server/internal/hostagent/consoleuser"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func launchLocal(entry launchEntry) error {
	token, err := consoleuser.Token(serviceWorkerMode.Load())
	if err != nil {
		return err
	}
	defer token.Close()
	exe := entry.target
	var args []string
	if entry.Kind == "steam" {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Valve\Steam`, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			return err
		}
		defer k.Close()
		dir, _, err := k.GetStringValue("InstallPath")
		if err != nil {
			return err
		}
		exe = filepath.Join(dir, "steam.exe")
		args = []string{"-applaunch", entry.target}
	}
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, token, false); err != nil {
		return err
	}
	defer windows.DestroyEnvironmentBlock(env)
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop, _ = windows.UTF16PtrFromString(`winsta0\default`)
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(token, app, line, nil, nil, false, windows.CREATE_UNICODE_ENVIRONMENT, env, dir, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}
