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

func Prompt(ctx context.Context) bool {
	return prompt(ctx, "允许本次 XDesk 远程连接？ / Allow this XDesk remote connection?")
}

func PromptAssistance(ctx context.Context) bool {
	return prompt(ctx, "另一个账号请求临时查看你的屏幕并控制键盘和鼠标，可以操作你的应用及文件。仅当你信任对方时才允许。 / Another account requests temporary screen, keyboard and mouse control. They can operate your apps and files. Allow only if you trust them.")
}

// Only the two fixed local messages above may be used. Never interpolate
// signaling data, including display names, account IDs or invitation codes.
func prompt(ctx context.Context, message string) bool {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `set answer to display dialog "`+message+`" buttons {"拒绝 / Deny", "允许 / Allow"} default button 1 cancel button 1 giving up after 19 with icon caution`, "-e", `if gave up of answer then error number -128`)
	case "linux":
		cmd = exec.CommandContext(ctx, "zenity", "--question", "--title=XDesk", "--text="+message, "--default-cancel", "--timeout=19")
	case "windows":
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference = 'Stop'; Add-Type -AssemblyName System.Windows.Forms; if ([System.Windows.Forms.MessageBox]::Show('`+message+`', 'XDesk', 'YesNo', 'Warning', 'Button2') -ne 'Yes') { exit 1 }`)
	default:
		return false
	}
	return cmd.Run() == nil
}
