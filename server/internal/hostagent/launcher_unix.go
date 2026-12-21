//go:build !windows

package hostagent

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func launchLocal(entry launchEntry) error {
	if os.Geteuid() == 0 {
		return errors.New("refusing to launch as root")
	}
	var cmd *exec.Cmd
	if entry.Kind == "steam" {
		if runtime.GOOS == "darwin" {
			cmd = exec.Command("/usr/bin/open", "steam://rungameid/"+entry.target)
		} else {
			cmd = exec.Command("steam", "-applaunch", entry.target)
		}
	} else if runtime.GOOS == "darwin" && strings.EqualFold(filepath.Ext(entry.target), ".app") {
		cmd = exec.Command("/usr/bin/open", entry.target)
	} else {
		cmd = exec.Command(entry.target)
		cmd.Dir = filepath.Dir(entry.target)
	}
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "XDESK_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
