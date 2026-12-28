//go:build !windows

package hostagent

import "os"

func withSessionDescriptorUser(run func() error) error { return run() }

func createSessionDescriptor(dir string) (*os.File, error) {
	return os.CreateTemp(dir, ".host-sessions-*")
}
