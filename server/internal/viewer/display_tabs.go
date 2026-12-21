package viewer

import (
	"fmt"
	"strings"
)

func (d DisplayTab) marker() string {
	var marker string
	if d.Main {
		marker = "★"
	}
	if d.Virtual {
		marker += "V"
	}
	return marker
}

func (d DisplayTab) tooltip() string {
	parts := []string{d.Name}
	var spec string
	if d.Width > 0 && d.Height > 0 {
		spec = fmt.Sprintf("%d×%d", d.Width, d.Height)
	}
	if d.RefreshRate > 0 {
		if spec != "" {
			spec += "@"
		}
		spec += fmt.Sprintf("%dHz", d.RefreshRate)
	}
	if spec != "" {
		parts = append(parts, spec)
	}
	var badges []string
	if d.Main {
		badges = append(badges, Localized("主屏", "Primary"))
	}
	if d.Virtual {
		badges = append(badges, Localized("虚拟屏", "Virtual"))
	}
	text := strings.Join(parts, " · ")
	if len(badges) > 0 {
		text += Localized("（", " (") + strings.Join(badges, " / ") + Localized("）", ")")
	}
	return text
}
