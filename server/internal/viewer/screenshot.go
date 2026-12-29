//go:build !android

package viewer

import "time"

func (s *Session) reportScreenshot(name string, err error) {
	switch {
	case err != nil && name != "":
		s.notifyTransientStatus(Localized("截图已保存，复制失败: ", "Screenshot saved, clipboard unavailable: ")+name, 3*time.Second)
	case err != nil:
		s.notifyTransientStatus(Localized("截图失败: ", "Screenshot failed: ")+err.Error(), 3*time.Second)
	default:
		s.notifyTransientStatus(Localized("已截图并复制: ", "Screenshot copied: ")+name, 3*time.Second)
	}
}
