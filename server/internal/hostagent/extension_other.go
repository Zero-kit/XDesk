//go:build !windows

package hostagent

func createExtension(w, h, hz int) (uint32, string) {
	return SetVirtualDisplay(true, w, h, hz), "extend_failed"
}
