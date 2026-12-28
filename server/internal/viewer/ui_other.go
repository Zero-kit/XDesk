//go:build android || (!windows && ((!darwin && !linux) || !cgo))

package viewer

func NativeAV1Supported(_ bool, _, _ int) bool      { return false }
func NativeHDR10Supported() bool                    { return false }
func EnqueueNativeFrame(_ []byte, _ string, _ bool) {}

func RestoreNativePointer()       {}
func SetNativeStatus(_, _ string) {}
func ShowNativeStreamHint()       {}

func SetNativeClipboard(_ string) {}

func SetNativeClipboardImage(_ []byte) {}

func SetNativeCursorShape(_ string) {}

func SetNativeCursorImage(_ string, _, _ int) {}

func SetNativeCursorLock(_ bool, _, _ int) {}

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
