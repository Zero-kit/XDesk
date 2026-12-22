package viewer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type viewerTheme int32

const (
	themeSystem viewerTheme = iota
	themeLight
	themeDark
)

func parseViewerTheme(value string) (viewerTheme, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "system":
		return themeSystem, true
	case "light":
		return themeLight, true
	case "dark":
		return themeDark, true
	default:
		return themeSystem, false
	}
}

func watchViewerTheme(ctx context.Context, initial viewerTheme, apply func(viewerTheme)) {
	if os.Getenv("XDESK_TAURI_IPC") == "" || os.Getenv("XDESK_TAURI_IPC_TOKEN") == "" {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	last := initial
	for {
		resp, err := desktopRequest(ctx, "/viewer-theme", nil)
		if err == nil {
			var value string
			if resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 64)).Decode(&value) == nil {
				if theme, ok := parseViewerTheme(value); ok && theme != last {
					last = theme
					apply(theme)
				}
			}
			resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
