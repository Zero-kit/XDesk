package filetransfer

import "golang.org/x/sys/windows"

// Called inside beginFS's user scope. Don't probe potentially offline mounts.
func listWindowsDrives() ([]remoteFSEntry, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	drives := make([]remoteFSEntry, 0, 8)
	for c := 'A'; c <= 'Z'; c++ {
		if mask&(1<<(c-'A')) != 0 {
			root := string(c) + ":\\"
			drives = append(drives, remoteFSEntry{Name: root, Path: root, IsDir: true})
		}
	}
	return drives, nil
}
