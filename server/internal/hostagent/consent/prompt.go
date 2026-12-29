// Package consent requests approval on the host's interactive desktop.
package consent

import (
	"context"
	"os/exec"
	"runtime"
	"sync/atomic"
	"time"
)

// Gate rejects overlapping prompts. Failure, timeout and cancellation all deny.
type Gate struct{ busy atomic.Bool }

func (g *Gate) Allow(ctx context.Context, ask func(context.Context) bool) bool {
	if ctx.Err() != nil || !g.busy.CompareAndSwap(false, true) {
		return false
	}
	defer g.busy.Store(false)
	prompt, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return ask(prompt) && prompt.Err() == nil
}

// Only fixed local text is passed to the OS. Never interpolate signaling data.
func Prompt(ctx context.Context) bool {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `set answer to display dialog "允许本次 XDesk 远程连接？ / Allow this XDesk remote connection?" buttons {"拒绝 / Deny", "允许 / Allow"} default button 1 cancel button 1 giving up after 19 with icon caution`, "-e", `if gave up of answer then error number -128`)
	case "linux":
		cmd = exec.CommandContext(ctx, "zenity", "--question", "--title=XDesk", "--text=允许本次远程连接？ / Allow this remote connection?", "--default-cancel", "--timeout=19")
	case "windows":
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `Add-Type -AssemblyName System.Windows.Forms; if ([System.Windows.Forms.MessageBox]::Show('Allow this remote connection?', 'XDesk', 'YesNo', 'Warning', 'Button2') -ne 'Yes') { exit 1 }`)
	default:
		return false
	}
	return cmd.Run() == nil
}
