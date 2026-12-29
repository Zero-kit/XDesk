//go:build windows && !arm64

package viewer

// On amd64, Go's Windows SyscallN mirrors the first four parameter words in
// XMM0–XMM3 and passes later parameters on the stack. A point is an 8-byte
// aggregate passed in one integer word.
const (
	chromeRoundBoxEntry   uintptr = 0
	chromeLineEntry       uintptr = 0
	chromeTextFormatEntry uintptr = 0
	chromeTextLayoutEntry uintptr = 0
)
