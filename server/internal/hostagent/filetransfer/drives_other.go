//go:build !windows

package filetransfer

func listWindowsDrives() ([]remoteFSEntry, error) { return nil, nil }
