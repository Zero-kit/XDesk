//go:build !windows

package consent

import (
	"context"
	"os/exec"
	"runtime"
)

// Only the two fixed local messages above may be used. Never interpolate
// signaling data, including display names, account IDs or invitation codes.
func prompt(ctx context.Context, message string) bool {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `set answer to display dialog "`+message+`" buttons {"拒绝 / Deny", "允许 / Allow"} default button 1 cancel button 1 giving up after 19 with icon caution`, "-e", `if gave up of answer then error number -128`)
	case "linux":
		cmd = exec.CommandContext(ctx, "zenity", "--question", "--title=XDesk", "--text="+message, "--default-cancel", "--timeout=19")
	default:
		return false
	}
	return cmd.Run() == nil
}
