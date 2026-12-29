package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

type Theme int32

const (
	ThemeSystem Theme = iota
	ThemeLight
	ThemeDark
)

func ParseTheme(value string) (Theme, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "system":
		return ThemeSystem, true
	case "light":
		return ThemeLight, true
	case "dark":
		return ThemeDark, true
	default:
		return ThemeSystem, false
	}
}

func WatchTheme(ctx context.Context, initial Theme, apply func(Theme)) {
	if !Available() {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	last := initial
	for {
		resp, err := request(ctx, "/viewer-theme", nil)
		if err == nil {
			var value string
			if resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 64)).Decode(&value) == nil {
				if theme, ok := ParseTheme(value); ok && theme != last {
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
