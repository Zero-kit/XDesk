// Package linuxclipboard shares PNG clipboard support for the Linux host
// and native viewer without adding a persistent clipboard polling process.
package linuxclipboard

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"time"
)

const clipboardImageMaxBytes = 4 << 20

func Available() bool {
	ctx := context.Background()
	return imageCommand(ctx, false) != nil && imageCommand(ctx, true) != nil
}

func imageCommand(ctx context.Context, write bool) *exec.Cmd {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		copyTool, copyErr := exec.LookPath("wl-copy")
		pasteTool, pasteErr := exec.LookPath("wl-paste")
		if copyErr == nil && pasteErr == nil {
			if write {
				return exec.CommandContext(ctx, copyTool, "--type", "image/png")
			}
			return exec.CommandContext(ctx, pasteTool, "--no-newline", "--type", "image/png")
		}
	}
	if p, err := exec.LookPath("xclip"); err == nil {
		if write {
			return exec.CommandContext(ctx, p, "-selection", "clipboard", "-t", "image/png", "-i")
		}
		return exec.CommandContext(ctx, p, "-selection", "clipboard", "-t", "image/png", "-o")
	}
	return nil
}

func ReadPNG() ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := imageCommand(ctx, false)
	if cmd == nil {
		return nil, false
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, false
	}
	out, err := io.ReadAll(io.LimitReader(pipe, clipboardImageMaxBytes+1))
	if len(out) > clipboardImageMaxBytes || err != nil {
		cancel()
	}
	if wait := cmd.Wait(); wait != nil || err != nil || len(out) == 0 || len(out) > clipboardImageMaxBytes {
		return nil, false
	}
	if len(out) < 8 || string(out[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, false
	}
	return out, true
}

func WritePNG(pngBytes []byte) bool {
	if len(pngBytes) == 0 || len(pngBytes) > clipboardImageMaxBytes {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := imageCommand(ctx, true)
	if cmd == nil {
		return false
	}
	cmd.Stdin = bytes.NewReader(pngBytes)
	return cmd.Run() == nil
}
