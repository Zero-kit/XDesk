//go:build android || (!windows && ((!darwin && !linux) || !cgo))

package viewer

func EnqueueNativeFrame(_ []byte, _ bool) {}

func SetNativeStatus(_, _ string) {}
func ShowNativeStreamHint()       {}

func SetNativeClipboard(_ string) {}

func SetNativeClipboardImage(_ []byte) {}

func SetNativeCursorShape(_ string) {}

func SetNativeCursorImage(_ string, _, _ int) {}

func SetNativeCursorLock(_ bool) {}

func SetNativeVideoRotation(_ int) {}

func RunNativeUI(_ string, s *Session) {
	if s != nil {
		s.Close()
	}
}

func SetNativeStreamState(_ string, _, _ int, _ string) {}
func SetNativeDisplays(_ []DisplayTab)                  {}
func SetNativeDisplay(_ string)                         {}
func SetNativeMaxFPS(_ int)                             {}
func PlayNativePCM(_ []int16)                           {}
