//go:build !windows

package winservice

import "os"

func WithSessionUser(run func() error) error { return run() }

func CreateSessionDescriptor(dir string) (*os.File, error) {
	return os.CreateTemp(dir, ".host-sessions-*")
}
