//go:build !windows

package filetransfer

func acquireFileScope(_ bool) (fileScope, error) { return fileScope{}, nil }
