//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	hostinput "xdesk/server/internal/hostagent/input"
)

func TestClipboardCommandLimit(t *testing.T) {
	if len(os.Args) == 4 && os.Args[2] == "--" {
		size := maxClipboardTextBytes
		if os.Args[3] == "oversize" {
			size++
		}
		_, _ = os.Stdout.WriteString(strings.Repeat("x", size))
		if os.Args[3] == "oversize" {
			time.Sleep(30 * time.Second)
		}
		os.Exit(0)
	}

	for _, test := range []struct {
		mode string
		size int
	}{{"limit", maxClipboardTextBytes}, {"oversize", 0}} {
		t.Run(test.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestClipboardCommandLimit$", "--", test.mode)
			text := readClipboardCommand(ctx, cmd)
			if len(text) != test.size || ctx.Err() != nil {
				t.Fatalf("got %d bytes, want %d; context: %v", len(text), test.size, ctx.Err())
			}
		})
	}
}

func TestLinuxTypeTextTimeout(t *testing.T) {
	if got := linuxTypeTextTimeout("a"); got != 2*time.Second {
		t.Fatalf("single rune timeout = %s", got)
	}
	ascii := linuxTypeTextTimeout(strings.Repeat("a", hostinput.MaxTextRunes))
	unicode := linuxTypeTextTimeout(strings.Repeat("字", hostinput.MaxTextRunes))
	if ascii != unicode || ascii <= time.Duration(hostinput.MaxTextRunes)*12*time.Millisecond || ascii > 120*time.Second {
		t.Fatalf("maximum length: ASCII timeout = %s, Unicode timeout = %s", ascii, unicode)
	}
}
