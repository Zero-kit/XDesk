//go:build !windows

package hostagent

func (a *Agent) windowsExtension(_ *peerSession, _, _, _ int, _ bool) {}
func closeExtension(_ uint32)                                         {}
func setManualMode(_ uint32, _, _, _ int) bool                        { return false }
