//go:build linux && (!cgo || android)

package hostagent

import "os"

const waylandCursorSupported = false

func openWaylandCursor(*os.File, uint32) waylandCursorWatch { return nil }
